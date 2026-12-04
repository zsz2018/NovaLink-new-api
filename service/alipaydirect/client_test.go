package alipaydirect

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testConfig(t *testing.T) (Config, *rsa.PrivateKey, *rsa.PrivateKey) {
	t.Helper()
	merchant, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	platform, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	config := Config{
		AppID: "2026000000000001", SellerID: "2088000000000001",
		PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(merchant)})),
		PublicKey:  base64.StdEncoding.EncodeToString(x509.MarshalPKCS1PublicKey(&platform.PublicKey)),
	}
	return config, merchant, platform
}

func signFixture(t *testing.T, key *rsa.PrivateKey, content string) string {
	t.Helper()
	checksum := sha256.Sum256([]byte(content))
	signature, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, checksum[:])
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(signature)
}

func TestPagePaySignsFrozenCheckout(t *testing.T) {
	config, merchant, platform := testConfig(t)
	pkcs8, err := x509.MarshalPKCS8PrivateKey(merchant)
	require.NoError(t, err)
	spki, err := x509.MarshalPKIXPublicKey(&platform.PublicKey)
	require.NoError(t, err)
	config.PrivateKey = base64.StdEncoding.EncodeToString(pkcs8)
	config.PublicKey = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki}))
	config.Sandbox = true
	client, err := New(config)
	require.NoError(t, err)
	now := time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC)
	client.now = func() time.Time { return now }
	trade := Trade{OrderNo: "ORDER_1", Subject: "账户充值", Amount: "50.10", ExpiresAt: now.Add(30 * time.Minute),
		NotifyURL: "https://merchant.example/alipay/notify", ReturnURL: "https://merchant.example/alipay/return"}

	for _, embedded := range []bool{false, true} {
		pageURL, err := client.PagePay(trade, embedded)
		require.NoError(t, err)
		checkout, err := url.Parse(pageURL)
		require.NoError(t, err)
		assert.Equal(t, "https://openapi-sandbox.dl.alipaydev.com/gateway.do", strings.SplitN(pageURL, "?", 2)[0])
		values := checkout.Query()
		assert.Equal(t, "alipay.trade.page.pay", values.Get("method"))
		assert.Equal(t, "2026-12-05 00:00:00", values.Get("timestamp"))
		assert.Equal(t, "RSA2", values.Get("sign_type"))
		assert.Equal(t, trade.NotifyURL, values.Get("notify_url"))
		assert.Equal(t, trade.ReturnURL, values.Get("return_url"))
		var biz map[string]string
		require.NoError(t, common.UnmarshalJsonStr(values.Get("biz_content"), &biz))
		assert.Equal(t, "ORDER_1", biz["out_trade_no"])
		assert.Equal(t, "账户充值", biz["subject"])
		assert.Equal(t, "50.10", biz["total_amount"])
		assert.Equal(t, "2026-12-05 00:30:00", biz["time_expire"])
		assert.Equal(t, "FAST_INSTANT_TRADE_PAY", biz["product_code"])
		if embedded {
			assert.Equal(t, "1", biz["qr_pay_mode"])
		} else {
			assert.NotContains(t, biz, "qr_pay_mode")
		}
		content := "app_id=" + config.AppID + "&biz_content=" + values.Get("biz_content") +
			"&charset=utf-8&format=JSON&method=alipay.trade.page.pay&notify_url=" + trade.NotifyURL +
			"&return_url=" + trade.ReturnURL + "&sign_type=RSA2&timestamp=2026-12-05 00:00:00&version=1.0"
		assert.Equal(t, signFixture(t, merchant, content), values.Get("sign"))
	}
	withoutURLs := trade
	withoutURLs.NotifyURL, withoutURLs.ReturnURL = "", ""
	pageURL, err := client.PagePay(withoutURLs, false)
	require.NoError(t, err)
	checkout, err := url.Parse(pageURL)
	require.NoError(t, err)
	assert.NotContains(t, checkout.Query(), "notify_url")
	assert.NotContains(t, checkout.Query(), "return_url")
	config.Sandbox = false
	production, err := New(config)
	require.NoError(t, err)
	production.now = client.now
	_, err = production.PagePay(withoutURLs, false)
	require.ErrorContains(t, err, "callback URL")

	now = now.Add(31 * time.Minute)
	_, err = client.PagePay(trade, false)
	require.Error(t, err)
}

type transportFunc func(*http.Request) (*http.Response, error)

func (transport transportFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func signedReply(t *testing.T, platform *rsa.PrivateKey, name, node string) string {
	t.Helper()
	return `{"` + name + `":` + node + `,"sign":"` + signFixture(t, platform, node) + `"}`
}

func TestGatewayVerifiesExactSignedResponse(t *testing.T) {
	config, _, platform := testConfig(t)
	client, err := New(config)
	require.NoError(t, err)
	const methodNode = "alipay_trade_query_response"
	const signedPayment = `{ "trade_no" : "20261204000001", "code":"10000", "out_trade_no":"ORDER_1", "trade_status":"TRADE_SUCCESS", "total_amount":"21.00", "receipt_amount":"20.00", "buyer_pay_amount":"19.00", "send_pay_date":"2026-12-05 00:00:00", "msg":"escaped \" and }", "optional":[{"nested":"other }"}] }`
	const absent = `{"code":"40004","sub_code":"ACQ.TRADE_NOT_EXIST"}`
	const closed = `{"code":"10000","out_trade_no":"ORDER_1","trade_status":"TRADE_CLOSED"}`
	const mismatchedOrder = `{"code":"10000","out_trade_no":"OTHER_ORDER","trade_status":"TRADE_CLOSED"}`
	const duplicate = `{"code":"10000","out_trade_no":"OTHER_ORDER","out_trade_no":"ORDER_1","trade_status":"TRADE_CLOSED"}`
	validReply := signedReply(t, platform, methodNode, signedPayment)
	for _, tc := range []struct {
		name, body, status string
		wantError          bool
		wantMissing        bool
	}{
		{name: "original bytes", body: validReply, status: StatusSuccess},
		{name: "closed with optional fields absent", body: signedReply(t, platform, methodNode, closed), status: StatusClosed},
		{name: "signed not found", body: signedReply(t, platform, methodNode, absent), wantError: true, wantMissing: true},
		{name: "signed generic error node", body: signedReply(t, platform, "error_response", absent), wantError: true, wantMissing: true},
		{name: "unsigned not found", body: `{"error_response":` + absent + `}`, wantError: true},
		{name: "tampered amount", body: strings.Replace(validReply, "21.00", "91.00", 1), wantError: true},
		{name: "wrong order", body: signedReply(t, platform, methodNode, mismatchedOrder), wantError: true},
		{name: "duplicate signed field", body: signedReply(t, platform, methodNode, duplicate), wantError: true},
		{name: "duplicate envelope node", body: `{"` + methodNode + `":{},` + validReply[1:], wantError: true},
		{name: "two response nodes", body: `{"error_response":{},` + validReply[1:], wantError: true},
		{name: "unexpected response node", body: signedReply(t, platform, "alipay_trade_close_response", closed), wantError: true},
		{name: "trailing JSON object", body: validReply + `{}`, wantError: true},
		{name: "oversized response", body: strings.Repeat(" ", maxResponseSize+1) + validReply, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client.http = &http.Client{Transport: transportFunc(func(request *http.Request) (*http.Response, error) {
				assert.Equal(t, http.MethodPost, request.Method)
				assert.Equal(t, "https://openapi.alipay.com/gateway.do", request.URL.String())
				require.NoError(t, request.ParseForm())
				assert.Equal(t, "alipay.trade.query", request.PostForm.Get("method"))
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			payment, err := client.Query(t.Context(), "ORDER_1")
			if tc.wantMissing {
				require.ErrorIs(t, err, ErrTradeNotExist)
			} else if tc.wantError {
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrTradeNotExist)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.status, payment.Status)
				assert.Empty(t, payment.SellerID)
				assert.Empty(t, payment.AppID)
				if tc.status == StatusSuccess {
					assert.Equal(t, "21.00", payment.Amount)
					assert.Equal(t, "20.00", payment.ReceiptAmount)
					assert.Equal(t, "19.00", payment.BuyerPayAmount)
					assert.Equal(t, time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC), payment.PaidAt.UTC())
				} else {
					assert.Empty(t, payment.Amount)
					assert.True(t, payment.PaidAt.IsZero())
				}
			}
		})
	}
}

func TestQueryByTradeNoVerifiesExactProviderNumberAndReturnsLocalNumber(t *testing.T) {
	config, _, platform := testConfig(t)
	client, err := New(config)
	require.NoError(t, err)
	const tradeNo = "20261204000001"
	const signedTrade = `{"code":"10000","trade_no":"20261204000001","out_trade_no":"ORDER_1","trade_status":"WAIT_BUYER_PAY","total_amount":"21.00"}`
	for _, tc := range []struct {
		name, body string
		wantError  bool
	}{
		{name: "matching signed identity", body: signedReply(t, platform, "alipay_trade_query_response", signedTrade)},
		{name: "different signed provider number", body: signedReply(t, platform, "alipay_trade_query_response", strings.Replace(signedTrade, tradeNo, "20261204000002", 1)), wantError: true},
		{name: "unsigned locator", body: `{"alipay_trade_query_response":` + signedTrade + `}`, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client.http = &http.Client{Transport: transportFunc(func(request *http.Request) (*http.Response, error) {
				require.NoError(t, request.ParseForm())
				assert.Equal(t, "alipay.trade.query", request.PostForm.Get("method"))
				assert.JSONEq(t, `{"trade_no":"`+tradeNo+`"}`, request.PostForm.Get("biz_content"))
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			payment, err := client.QueryByTradeNo(t.Context(), tradeNo)
			if tc.wantError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tradeNo, payment.TradeNo)
			assert.Equal(t, "ORDER_1", payment.OrderNo)
		})
	}
}

func TestGatewayDoesNotFollowRedirects(t *testing.T) {
	config, _, _ := testConfig(t)
	client, err := New(config)
	require.NoError(t, err)
	httpClient := *client.http
	var hosts []string
	httpClient.Transport = transportFunc(func(request *http.Request) (*http.Response, error) {
		hosts = append(hosts, request.URL.Host)
		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{
			"Location": []string{"https://outside.example/gateway.do"},
		}, Body: http.NoBody}, nil
	})
	client.http = &httpClient
	_, err = client.Query(t.Context(), "ORDER_1")
	require.ErrorContains(t, err, "HTTP 307")
	assert.Equal(t, []string{"openapi.alipay.com"}, hosts)
}

func TestPrecreateAndClose(t *testing.T) {
	config, _, platform := testConfig(t)
	client, err := New(config)
	require.NoError(t, err)
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	client.now = func() time.Time { return now }
	trade := Trade{OrderNo: "ORDER_1", Subject: "Wallet top-up", Amount: "1.00", ExpiresAt: now.Add(15 * time.Minute),
		NotifyURL: "https://merchant.example/alipay/notify"}
	const officialQR = "https://qr.alipay.com/a1b2c3"
	for _, tc := range []struct {
		name, method, node string
		errorIs            error
		wantError          bool
		sandboxWithoutURL  bool
	}{
		{name: "signed QR", method: "precreate", node: `{"code":"10000","out_trade_no":"ORDER_1","qr_code":"` + officialQR + `"}`},
		{name: "sandbox QR without callback", method: "precreate", node: `{"code":"10000","out_trade_no":"ORDER_1","qr_code":"` + officialQR + `"}`, sandboxWithoutURL: true},
		{name: "unrecognized QR origin", method: "precreate", node: `{"code":"10000","out_trade_no":"ORDER_1","qr_code":"https://qr.alipay.com.evil.example/qr"}`, wantError: true},
		{name: "signed close", method: "close", node: `{"code":"10000","out_trade_no":"ORDER_1","trade_no":"20261204"}`},
		{name: "close already closed", method: "close", node: `{"code":"40004","sub_code":"ACQ.TRADE_HAS_CLOSE"}`, errorIs: ErrTradeClosed},
		{name: "close missing", method: "close", node: `{"code":"40004","sub_code":"ACQ.TRADE_NOT_EXIST"}`, errorIs: ErrTradeNotExist},
		{name: "close invalid state", method: "close", node: `{"code":"40004","sub_code":"ACQ.TRADE_STATUS_ERROR"}`, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, trade := *client, trade
			if tc.sandboxWithoutURL {
				client.gateway = sandboxGateway
				trade.NotifyURL = ""
			}
			client.http = &http.Client{Transport: transportFunc(func(request *http.Request) (*http.Response, error) {
				require.NoError(t, request.ParseForm())
				assert.Equal(t, "alipay.trade."+tc.method, request.PostForm.Get("method"))
				var biz map[string]string
				require.NoError(t, common.UnmarshalJsonStr(request.PostForm.Get("biz_content"), &biz))
				assert.Equal(t, "ORDER_1", biz["out_trade_no"])
				if tc.method == "precreate" {
					assert.Equal(t, "FACE_TO_FACE_PAYMENT", biz["product_code"])
					assert.Equal(t, "2026-12-04 08:15:00", biz["time_expire"])
					assert.Equal(t, config.SellerID, biz["seller_id"])
					if tc.sandboxWithoutURL {
						assert.Equal(t, sandboxGateway, request.URL.String())
						assert.NotContains(t, request.PostForm, "notify_url")
						assert.NotContains(t, request.PostForm, "return_url")
					} else {
						assert.Equal(t, trade.NotifyURL, request.PostForm.Get("notify_url"))
					}
				}
				body := signedReply(t, platform, "alipay_trade_"+tc.method+"_response", tc.node)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			var err error
			if tc.method == "precreate" {
				var qr string
				qr, err = client.Precreate(context.Background(), trade)
				if !tc.wantError {
					assert.Equal(t, officialQR, qr)
				}
			} else {
				err = client.Close(t.Context(), trade.OrderNo)
			}
			if tc.errorIs != nil {
				require.ErrorIs(t, err, tc.errorIs)
			} else if tc.wantError {
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrTradeClosed)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestNotifyVerifiesOriginalShopAndSeparatesRefundEvidence(t *testing.T) {
	config, _, platform := testConfig(t)
	client, err := New(config)
	require.NoError(t, err)
	const refundTime = "2026-12-05 09:00:00"
	for _, tc := range []struct {
		name, key, value, status string
		refund                   RefundKind
		wantError                bool
	}{
		{name: "paid without refund", status: StatusSuccess, refund: RefundNone},
		{name: "closure without refund evidence", status: StatusClosed, refund: RefundNone},
		{name: "partial refund on paid trade", status: StatusSuccess, key: "refund_fee", value: "3.20", refund: RefundReported},
		{name: "fully refunded closed trade", status: StatusClosed, key: "refund_fee", value: "12.30", refund: RefundFull},
		{name: "refund without amount", status: StatusSuccess, key: "gmt_refund", value: refundTime, refund: RefundReported},
		{name: "refund request ID", status: StatusSuccess, key: "out_biz_no", value: "REFUND_1", refund: RefundReported},
		{name: "different authorized app", status: StatusSuccess, key: "auth_app_id", value: "2026000000000002", wantError: true},
		{name: "wrong seller", status: StatusSuccess, key: "seller_id", value: "2088000000000002", wantError: true},
		{name: "missing application", status: StatusSuccess, key: "app_id", wantError: true},
		{name: "unescaped field separator", status: StatusSuccess, key: "subject", value: "Title&x=1", wantError: true},
		{name: "malformed total amount", status: StatusSuccess, key: "total_amount", value: "1e3", wantError: true},
		{name: "unsupported status", status: "OTHER", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := map[string]string{
				"app_id": config.AppID, "seller_id": config.SellerID, "out_trade_no": "ORDER_1", "trade_no": "20261204000001",
				"notify_id": "event123", "notify_type": "trade_status_sync", "notify_time": "2026-12-05 09:01:01", "charset": "utf-8", "version": "1.0",
				"total_amount": "12.30", "receipt_amount": "12.00", "buyer_pay_amount": "11.00", "trade_status": tc.status,
				"gmt_payment": "2026-12-04 15:58:00",
			}
			if tc.key != "" {
				params[tc.key] = tc.value
			}
			values := url.Values{}
			for key, value := range params {
				values.Set(key, value)
			}
			values.Set("sign_type", "RSA2")
			values.Set("sign", signFixture(t, platform, signingContent(params)))
			payment, err := client.VerifyNotify(values)
			if tc.wantError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, config.AppID, payment.AppID)
			assert.Equal(t, config.SellerID, payment.SellerID)
			assert.Equal(t, "event123", payment.EventID)
			assert.Equal(t, "12.30", payment.Amount)
			assert.Equal(t, "12.00", payment.ReceiptAmount)
			assert.Equal(t, "11.00", payment.BuyerPayAmount)
			assert.Equal(t, tc.refund, payment.RefundKind())
			assert.Equal(t, tc.status, payment.Status)
			assert.Equal(t, time.Date(2026, 12, 4, 7, 58, 0, 0, time.UTC), payment.PaidAt.UTC())
			values.Add("total_amount", "12.30")
			_, err = client.VerifyNotify(values)
			require.Error(t, err)
			values.Set("total_amount", "13.30")
			_, err = client.VerifyNotify(values)
			require.Error(t, err)
		})
	}
}
