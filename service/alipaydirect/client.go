// Package alipaydirect implements the Alipay Open Platform RSA2 payment protocol.
package alipaydirect

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	_ "time/tzdata" // Ensure Asia/Shanghai is available on Windows and minimal images.
)

const (
	productionGateway = "https://openapi.alipay.com/gateway.do"
	sandboxGateway    = "https://openapi-sandbox.dl.alipaydev.com/gateway.do"
	timestampFormat   = "2006-01-02 15:04:05"
	maxResponseSize   = 256 << 10

	StatusWaiting  = "WAIT_BUYER_PAY"
	StatusClosed   = "TRADE_CLOSED"
	StatusSuccess  = "TRADE_SUCCESS"
	StatusFinished = "TRADE_FINISHED"
)

var (
	// ErrTradeNotExist is returned only after verifying a signed ACQ.TRADE_NOT_EXIST rejection.
	ErrTradeNotExist = errors.New("alipay trade does not exist")
	// ErrTradeClosed denotes an explicit signed already-closed rejection. Query returns StatusClosed instead.
	ErrTradeClosed = errors.New("alipay trade is already closed")

	accountID = regexp.MustCompile(`^[0-9]{16}$`)
	orderID   = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	tradeID   = regexp.MustCompile(`^[0-9]{1,64}$`)
	money     = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,2})?$`)
	codeToken = regexp.MustCompile(`^[A-Za-z0-9_.]{1,64}$`)

	gatewayHTTP = &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:   true,
			TLSHandshakeTimeout: 5 * time.Second,
			IdleConnTimeout:     90 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

type Config struct {
	AppID, SellerID, PrivateKey, PublicKey string
	Sandbox                                bool
}

type Client struct {
	appID, sellerID string
	gateway         string
	privateKey      *rsa.PrivateKey
	publicKey       *rsa.PublicKey
	http            *http.Client
	location        *time.Location
	now             func() time.Time
}

// Trade contains the immutable order terms for creating a checkout.
// Amount is an exact CNY decimal, and ExpiresAt is the original absolute deadline.
type Trade struct {
	OrderNo, Subject, Amount, NotifyURL, ReturnURL string
	ExpiresAt                                      time.Time
}

func New(config Config) (*Client, error) {
	appID, sellerID := strings.TrimSpace(config.AppID), strings.TrimSpace(config.SellerID)
	if !accountID.MatchString(appID) || !accountID.MatchString(sellerID) {
		return nil, errors.New("alipay app ID and seller ID must each have 16 digits")
	}
	privateDER, err := keyDER(config.PrivateKey)
	if err != nil {
		return nil, errors.New("invalid alipay merchant private key encoding")
	}
	privateKey, err := x509.ParsePKCS1PrivateKey(privateDER)
	if err != nil {
		key, parseErr := x509.ParsePKCS8PrivateKey(privateDER)
		privateKey, _ = key.(*rsa.PrivateKey)
		if parseErr != nil || privateKey == nil {
			return nil, errors.New("alipay merchant private key must be PKCS#1 or PKCS#8 RSA")
		}
	}
	if privateKey.N.BitLen() < 2048 || privateKey.N.BitLen() > 8192 {
		return nil, errors.New("alipay merchant RSA private key must have 2048 to 8192 bits")
	}
	publicDER, err := keyDER(config.PublicKey)
	if err != nil {
		return nil, errors.New("invalid alipay platform public key encoding")
	}
	publicKey, err := x509.ParsePKCS1PublicKey(publicDER)
	if err != nil {
		key, parseErr := x509.ParsePKIXPublicKey(publicDER)
		publicKey, _ = key.(*rsa.PublicKey)
		if parseErr != nil || publicKey == nil {
			return nil, errors.New("alipay platform public key must be PKCS#1 or SPKI RSA")
		}
	}
	if publicKey.N.BitLen() < 2048 || publicKey.N.BitLen() > 8192 {
		return nil, errors.New("alipay platform RSA public key must have 2048 to 8192 bits")
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return nil, fmt.Errorf("load Alipay timezone: %w", err)
	}
	gateway := productionGateway
	if config.Sandbox {
		gateway = sandboxGateway
	}
	return &Client{appID: appID, sellerID: sellerID, gateway: gateway, privateKey: privateKey,
		publicKey: publicKey, http: gatewayHTTP, location: location, now: time.Now}, nil
}

func keyDER(text string) ([]byte, error) {
	text = strings.TrimSpace(text)
	if len(text) > 32<<10 {
		return nil, errors.New("oversized RSA key")
	}
	if strings.HasPrefix(text, "-----BEGIN ") {
		block, rest := pem.Decode([]byte(text))
		if block == nil || len(block.Headers) != 0 || len(strings.TrimSpace(string(rest))) != 0 {
			return nil, errors.New("invalid PEM key")
		}
		return block.Bytes, nil
	}
	return base64.StdEncoding.Strict().DecodeString(strings.Join(strings.Fields(text), ""))
}

// PagePay creates a signed browser checkout URL. Set embedded only after the
// merchant's contract has been verified to support the official iframe QR mode.
func (c *Client) PagePay(trade Trade, embedded bool) (string, error) {
	biz, err := c.tradeContent(trade, 15*24*time.Hour)
	if err != nil {
		return "", err
	}
	biz["product_code"] = "FAST_INSTANT_TRADE_PAY"
	if embedded {
		biz["qr_pay_mode"] = "1"
	}
	values, err := c.requestValues("alipay.trade.page.pay", biz, trade.NotifyURL, trade.ReturnURL)
	if err != nil {
		return "", err
	}
	return c.gateway + "?" + values.Encode(), nil
}

// Precreate returns the official QR content for a merchant with face-to-face payments enabled.
func (c *Client) Precreate(ctx context.Context, trade Trade) (string, error) {
	biz, err := c.tradeContent(trade, 2*time.Hour)
	if err != nil {
		return "", err
	}
	biz["product_code"] = "FACE_TO_FACE_PAYMENT"
	biz["seller_id"] = c.sellerID
	fields, err := c.call(ctx, "alipay.trade.precreate", biz, trade.NotifyURL)
	if err != nil {
		return "", err
	}
	if err := fields.checkOrder(trade.OrderNo); err != nil {
		return "", err
	}
	qrCode, err := fields.text("qr_code")
	if err != nil || len(qrCode) > 2048 {
		return "", errors.New("invalid alipay QR code")
	}
	qrURL, err := url.Parse(qrCode)
	if err != nil || qrURL.Scheme != "https" || qrURL.Host != "qr.alipay.com" || qrURL.User != nil || qrURL.Path == "" || qrURL.Path == "/" {
		return "", errors.New("invalid alipay QR code")
	}
	return qrCode, nil
}

func (c *Client) tradeContent(trade Trade, maxLifetime time.Duration) (map[string]string, error) {
	if !orderID.MatchString(trade.OrderNo) {
		return nil, errors.New("invalid alipay merchant order number")
	}
	if !utf8.ValidString(trade.Subject) || strings.TrimSpace(trade.Subject) == "" ||
		utf8.RuneCountInString(trade.Subject) > 256 || strings.ContainsAny(trade.Subject, "/=&") ||
		strings.ContainsFunc(trade.Subject, unicode.IsControl) {
		return nil, errors.New("invalid alipay trade subject")
	}
	cents, ok := amountCents(trade.Amount)
	if !ok || cents < 1 || cents > 10_000_000_000 {
		return nil, errors.New("invalid alipay trade amount")
	}
	if (trade.NotifyURL != "" || c.gateway != sandboxGateway) && !validCallbackURL(trade.NotifyURL) ||
		trade.ReturnURL != "" && !validCallbackURL(trade.ReturnURL) {
		return nil, errors.New("invalid alipay callback URL")
	}
	deadline := trade.ExpiresAt.Truncate(time.Second)
	remaining := deadline.Sub(c.now())
	if remaining <= 0 || remaining > maxLifetime {
		return nil, errors.New("invalid alipay trade expiry")
	}
	return map[string]string{
		"out_trade_no": trade.OrderNo,
		"subject":      trade.Subject,
		"total_amount": trade.Amount,
		"time_expire":  deadline.In(c.location).Format(timestampFormat),
	}, nil
}

func validCallbackURL(value string) bool {
	if len(value) > 2048 || strings.ContainsAny(value, "&#") {
		return false
	}
	parsed, err := url.Parse(value)
	return err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil
}

func amountCents(amount string) (int64, bool) {
	if !money.MatchString(amount) {
		return 0, false
	}
	whole, fraction, _ := strings.Cut(amount, ".")
	yuan, _ := strconv.ParseInt(whole, 10, 64)
	cents, _ := strconv.ParseInt((fraction + "00")[:2], 10, 64)
	return yuan*100 + cents, true
}

func (c *Client) requestValues(method string, biz map[string]string, notifyURL, returnURL string) (url.Values, error) {
	payload, err := common.Marshal(biz)
	if err != nil {
		return nil, fmt.Errorf("encode alipay request: %w", err)
	}
	params := map[string]string{
		"app_id": c.appID, "method": method, "format": "JSON", "charset": "utf-8",
		"sign_type": "RSA2", "timestamp": c.now().In(c.location).Format(timestampFormat),
		"version": "1.0", "biz_content": string(payload),
	}
	if notifyURL != "" {
		params["notify_url"] = notifyURL
	}
	if returnURL != "" {
		params["return_url"] = returnURL
	}
	digest := sha256.Sum256([]byte(signingContent(params)))
	signature, err := rsa.SignPKCS1v15(nil, c.privateKey, crypto.SHA256, digest[:])
	if err != nil {
		return nil, fmt.Errorf("sign alipay request: %w", err)
	}
	values := make(url.Values, len(params)+1)
	for key, value := range params {
		values.Set(key, value)
	}
	values.Set("sign", base64.StdEncoding.EncodeToString(signature))
	return values, nil
}

// signingContent implements the Alipay field signature convention on decoded values.
func signingContent(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for key, value := range params {
		if value != "" {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	var content strings.Builder
	for i, key := range keys {
		if i > 0 {
			content.WriteByte('&')
		}
		content.WriteString(key)
		content.WriteByte('=')
		content.WriteString(params[key])
	}
	return content.String()
}

func (c *Client) verifySignature(content []byte, signature string) error {
	if len(signature) != base64.StdEncoding.EncodedLen(c.publicKey.Size()) {
		return errors.New("invalid alipay RSA2 signature")
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(signature)
	if err != nil {
		return errors.New("invalid alipay RSA2 signature")
	}
	digest := sha256.Sum256(content)
	if rsa.VerifyPKCS1v15(c.publicKey, crypto.SHA256, digest[:], decoded) != nil {
		return errors.New("invalid alipay RSA2 signature")
	}
	return nil
}

func (c *Client) call(ctx context.Context, method string, biz map[string]string, notifyURL string) (signedFields, error) {
	values, err := c.requestValues(method, biz, notifyURL, "")
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.gateway, strings.NewReader(values.Encode()))
	if err != nil {
		return nil, fmt.Errorf("build alipay %s request: %w", method, err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	request.Header.Set("Accept", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("alipay %s transport: %w", method, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("alipay %s returned HTTP %d", method, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseSize+1))
	if err != nil || len(body) > maxResponseSize {
		return nil, fmt.Errorf("unreadable or oversized alipay %s response", method)
	}
	return c.verifyResponse(method, body)
}
