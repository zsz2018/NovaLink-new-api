package openai

import (
	"fmt"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func OpenaiRealtimeHandler(c *gin.Context, info *relaycommon.RelayInfo) (*types.NewAPIError, *dto.RealtimeUsage) {
	if info == nil || info.ClientWs == nil || info.TargetWs == nil {
		return types.NewError(fmt.Errorf("invalid websocket connection"), types.ErrorCodeBadResponse), nil
	}

	info.IsStream = true
	clientConn := info.ClientWs
	targetConn := info.TargetWs

	clientClosed := make(chan struct{})
	targetClosed := make(chan struct{})
	sendChan := make(chan []byte, 100)
	receiveChan := make(chan []byte, 100)
	errChan := make(chan error, 2)

	var localUsage, clientUsage, sumUsage dto.RealtimeUsage
	var usageMu sync.Mutex
	var readers sync.WaitGroup
	reportErr := func(err error) {
		select {
		case errChan <- err:
		default:
		}
	}
	countTokens := func(event dto.RealtimeEvent) (int, int, error) {
		usageMu.Lock()
		defer usageMu.Unlock()
		return service.CountTokenRealtime(info, event, info.UpstreamModelName)
	}
	takeClientUsage := func() dto.RealtimeUsage {
		usageMu.Lock()
		defer usageMu.Unlock()
		delta := clientUsage
		clientUsage = dto.RealtimeUsage{}
		return delta
	}

	// The request plugins answer the client and cancel upstream responses
	// from either reader, so each socket takes one writer at a time.
	var clientWriteMu, targetWriteMu sync.Mutex
	writeClient := func(message []byte) error {
		clientWriteMu.Lock()
		defer clientWriteMu.Unlock()
		return helper.WssString(c, clientConn, string(message))
	}
	writeTarget := func(message []byte) error {
		targetWriteMu.Lock()
		defer targetWriteMu.Unlock()
		return helper.WssString(c, targetConn, string(message))
	}
	plugins := requestplugin.NewRealtime(c, info, func(message []byte) {
		if err := writeClient(message); err != nil {
			reportErr(fmt.Errorf("error writing to client: %v", err))
		}
	}, func(message []byte) {
		if err := writeTarget(message); err != nil {
			reportErr(fmt.Errorf("error writing to target: %v", err))
		}
	})
	if plugins != nil {
		// The consume log reads what the plugins did once the session ends.
		defer plugins.Close(info)
	}

	readers.Add(1)
	gopool.Go(func() {
		defer readers.Done()
		defer func() {
			if r := recover(); r != nil {
				reportErr(fmt.Errorf("panic in client reader: %v", r))
			}
		}()
		for {
			select {
			case <-c.Done():
				return
			default:
				_, message, err := clientConn.ReadMessage()
				if err != nil {
					if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
						reportErr(fmt.Errorf("error reading from client: %v", err))
					}
					close(clientClosed)
					return
				}

				realtimeEvent := &dto.RealtimeEvent{}
				err = common.Unmarshal(message, realtimeEvent)
				if err != nil {
					reportErr(fmt.Errorf("error unmarshalling message: %v", err))
					return
				}
				if plugins != nil {
					patched, dropped := plugins.ClientEvent(realtimeEvent.Type, message)
					if dropped {
						continue
					}
					if patched != nil {
						message, realtimeEvent = patched, &dto.RealtimeEvent{}
						if err = common.Unmarshal(message, realtimeEvent); err != nil {
							reportErr(fmt.Errorf("error unmarshalling message: %v", err))
							return
						}
					}
				}

				if realtimeEvent.Type == dto.RealtimeEventTypeSessionUpdate && realtimeEvent.Session != nil && realtimeEvent.Session.Tools != nil {
					usageMu.Lock()
					info.RealtimeTools = realtimeEvent.Session.Tools
					usageMu.Unlock()
				}

				textToken, audioToken, err := countTokens(*realtimeEvent)
				if err != nil {
					reportErr(fmt.Errorf("error counting text token: %v", err))
					return
				}
				logger.LogInfo(c, common.LogText("type: %s, textToken: %d, audioToken: %d", realtimeEvent.Type, textToken, audioToken))
				usageMu.Lock()
				addRealtimeUsage(&clientUsage, &dto.RealtimeUsage{
					TotalTokens: textToken + audioToken, InputTokens: textToken + audioToken,
					InputTokenDetails: dto.InputTokenDetails{TextTokens: textToken, AudioTokens: audioToken},
				})
				usageMu.Unlock()

				err = writeTarget(message)
				if err != nil {
					reportErr(fmt.Errorf("error writing to target: %v", err))
					return
				}

				select {
				case sendChan <- message:
				default:
				}
			}
		}
	})

	readers.Add(1)
	gopool.Go(func() {
		defer readers.Done()
		defer func() {
			if r := recover(); r != nil {
				reportErr(fmt.Errorf("panic in target reader: %v", r))
			}
		}()
		for {
			select {
			case <-c.Done():
				return
			default:
				_, message, err := targetConn.ReadMessage()
				if err != nil {
					if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
						reportErr(fmt.Errorf("error reading from target: %v", err))
					}
					close(targetClosed)
					return
				}
				info.SetFirstResponseTime()
				realtimeEvent := &dto.RealtimeEvent{}
				err = common.Unmarshal(message, realtimeEvent)
				if err != nil {
					reportErr(fmt.Errorf("error unmarshalling message: %v", err))
					return
				}

				// quota is what a response.done was charged.
				quota := 0
				if realtimeEvent.Type == dto.RealtimeEventTypeResponseDone {
					var realtimeUsage *dto.RealtimeUsage
					if realtimeEvent.Response != nil {
						realtimeUsage = realtimeEvent.Response.Usage
					}
					inputUsage := takeClientUsage()
					var responseUsage dto.RealtimeUsage
					if realtimeUsage != nil {
						// Provider usage replaces local estimates for this response.
						addRealtimeUsage(&responseUsage, realtimeUsage)
					} else {
						addRealtimeUsage(&localUsage, &inputUsage)
						textToken, audioToken, err := countTokens(*realtimeEvent)
						if err != nil {
							reportErr(fmt.Errorf("error counting text token: %v", err))
							return
						}
						logger.LogInfo(c, common.LogText("type: %s, textToken: %d, audioToken: %d", realtimeEvent.Type, textToken, audioToken))
						usageMu.Lock()
						info.IsFirstRequest = false
						usageMu.Unlock()
						addRealtimeUsage(&localUsage, &dto.RealtimeUsage{
							TotalTokens: textToken + audioToken, InputTokens: textToken + audioToken,
							InputTokenDetails: dto.InputTokenDetails{TextTokens: textToken, AudioTokens: audioToken},
						})
						responseUsage = localUsage
					}
					// Drain the response before reserving so shutdown cannot replay it.
					localUsage = dto.RealtimeUsage{}
					quota, err = preConsumeUsage(c, info, &responseUsage, &sumUsage)
					if err != nil {
						reportErr(fmt.Errorf("error consume usage: %v", err))
						return
					}
					logger.LogInfo(c, common.LogText("realtime streaming sumUsage: %v", &sumUsage))

				} else if realtimeEvent.Type == dto.RealtimeEventTypeSessionUpdated || realtimeEvent.Type == dto.RealtimeEventTypeSessionCreated {
					realtimeSession := realtimeEvent.Session
					if realtimeSession != nil {
						usageMu.Lock()
						info.InputAudioFormat = common.GetStringIfEmpty(realtimeSession.InputAudioFormat, info.InputAudioFormat)
						info.OutputAudioFormat = common.GetStringIfEmpty(realtimeSession.OutputAudioFormat, info.OutputAudioFormat)
						usageMu.Unlock()
					}
				} else {
					textToken, audioToken, err := countTokens(*realtimeEvent)
					if err != nil {
						reportErr(fmt.Errorf("error counting text token: %v", err))
						return
					}
					logger.LogInfo(c, common.LogText("type: %s, textToken: %d, audioToken: %d", realtimeEvent.Type, textToken, audioToken))
					addRealtimeUsage(&localUsage, &dto.RealtimeUsage{
						TotalTokens: textToken + audioToken, OutputTokens: textToken + audioToken,
						OutputTokenDetails: dto.OutputTokenDetails{TextTokens: textToken, AudioTokens: audioToken},
					})
				}

				if plugins != nil {
					var responseUsage *dto.RealtimeUsage
					if realtimeEvent.Response != nil {
						responseUsage = realtimeEvent.Response.Usage
					}
					plugins.ServerEvent(realtimeEvent.Type, message, responseUsage, quota)
				} else if err = writeClient(message); err != nil {
					reportErr(fmt.Errorf("error writing to client: %v", err))
					return
				}

				select {
				case receiveChan <- message:
				default:
				}
			}
		}
	})

	select {
	case <-clientClosed:
	case <-targetClosed:
	case err := <-errChan:
		//return service.OpenAIErrorWrapper(err, "realtime_error", http.StatusInternalServerError), nil
		logger.LogError(c, common.LogText("realtime error: %s", err.Error()))
	case <-c.Done():
	}

	// Stop both readers before flushing pending usage so closing and
	// response.done cannot account for the same usage concurrently.
	_ = clientConn.Close()
	_ = targetConn.Close()
	readers.Wait()
	inputUsage := takeClientUsage()
	addRealtimeUsage(&localUsage, &inputUsage)
	if localUsage.TotalTokens != 0 {
		if _, err := preConsumeUsage(c, info, &localUsage, &sumUsage); err != nil {
			logger.LogError(c, common.LogText("error consume usage: %v", err))
		}
	}
	return nil, &sumUsage
}

func preConsumeUsage(ctx *gin.Context, info *relaycommon.RelayInfo, usage, totalUsage *dto.RealtimeUsage) (int, error) {
	// The provider has already done the work. A failed hold stops the socket
	// but does not remove this usage from final settlement.
	addRealtimeUsage(totalUsage, usage)
	return service.PreWssConsumeQuota(ctx, info, usage)
}

func addRealtimeUsage(total, usage *dto.RealtimeUsage) {
	clamped := false
	add := func(current, delta int) int {
		// Bound before adding to prevent overflow and keep counts exactly
		// representable by the pricing and log serializers.
		safeDelta := min(max(delta, 0), common.MaxWalletQuota-current)
		clamped = clamped || delta != safeDelta
		return current + safeDelta
	}
	total.TotalTokens = add(total.TotalTokens, usage.TotalTokens)
	total.InputTokens = add(total.InputTokens, usage.InputTokens)
	total.OutputTokens = add(total.OutputTokens, usage.OutputTokens)
	total.InputTokenDetails.CachedTokens = add(total.InputTokenDetails.CachedTokens, usage.InputTokenDetails.CachedTokens)
	total.InputTokenDetails.TextTokens = add(total.InputTokenDetails.TextTokens, usage.InputTokenDetails.TextTokens)
	total.InputTokenDetails.AudioTokens = add(total.InputTokenDetails.AudioTokens, usage.InputTokenDetails.AudioTokens)
	total.OutputTokenDetails.TextTokens = add(total.OutputTokenDetails.TextTokens, usage.OutputTokenDetails.TextTokens)
	total.OutputTokenDetails.AudioTokens = add(total.OutputTokenDetails.AudioTokens, usage.OutputTokenDetails.AudioTokens)
	if clamped {
		common.SysError(common.LogText("realtime token counts exceed supported bounds"))
	}
}
