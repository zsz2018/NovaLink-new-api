package openai

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestRealtimeWalletSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	ratio_setting.InitRatioSettings()
	const modelName = "gpt-4o-realtime-preview"
	const modelRatio = 2.5

	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db, started := realtimeSettlementDB(t, dialect)
			for _, tc := range []struct {
				name          string
				startingQuota int
				fixedPrice    bool
				preCutover    bool
				subscription  bool
				responses     []int
				closingDelta  bool
				failsOnDone   bool
				wantHeld      int
				wantCharge    int
				wantInput     int
				wantOutput    int
			}{
				{name: "fixed price settles once", startingQuota: 300, fixedPrice: true, responses: []int{40, 80}, wantHeld: 50, wantCharge: 50, wantInput: 120},
				{name: "pre-cutover fixed price keeps legacy per-response charges", startingQuota: 1000, fixedPrice: true, preCutover: true, responses: []int{40, 80}, wantHeld: 50, wantCharge: 300, wantInput: 120},
				{name: "subscription remains the funding source", startingQuota: 1000, subscription: true, responses: []int{40, 80}, wantHeld: 300, wantCharge: 300, wantInput: 120},
				{name: "fixed price settles once on a subscription", startingQuota: 1000, subscription: true, fixedPrice: true, responses: []int{40, 80}, wantHeld: 50, wantCharge: 50, wantInput: 120},
				{name: "failed response hold still settles measured usage", startingQuota: 150, responses: []int{40, 80}, failsOnDone: true, wantHeld: 100, wantCharge: 300, wantInput: 120},
				{name: "failed closing hold still settles pending usage", startingQuota: 100, responses: []int{40}, closingDelta: true, wantHeld: 100, wantCharge: 110, wantInput: 40, wantOutput: 1},
				{name: "aggregate exceeds a single response limit", startingQuota: 4_000_000_000, responses: []int{600_000_000, 600_000_000}, wantHeld: 3_000_000_000, wantCharge: 3_000_000_000, wantInput: 1_200_000_000},
				{name: "oversized response cannot erase an earlier response", startingQuota: 2_000_000_000, responses: []int{600_000_000, common.MaxWalletQuota}, failsOnDone: true, wantHeld: 1_500_000_000, wantCharge: 1_500_000_000 + common.MaxQuota, wantInput: common.MaxWalletQuota},
			} {
				t.Run(tc.name, func(t *testing.T) {
					id := common.GetUUID()
					user := model.User{Username: "realtime-" + id[:8], AffCode: id, Quota: tc.startingQuota, Status: common.UserStatusEnabled}
					require.NoError(t, db.Create(&user).Error)
					token := model.Token{UserId: user.Id, Key: common.GetUUID(), RemainQuota: tc.startingQuota, Status: common.TokenStatusEnabled}
					require.NoError(t, db.Create(&token).Error)
					channel := model.Channel{Name: "realtime", Key: "unused", Status: common.ChannelStatusEnabled}
					require.NoError(t, db.Create(&channel).Error)

					ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
					ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/realtime", nil)
					start := started
					if tc.preCutover {
						start = start.Add(-time.Second)
					}
					info := &relaycommon.RelayInfo{
						StartTime: start, RequestId: common.GetUUID(), OriginModelName: modelName,
						UsingGroup: "default", UserGroup: "default", UserId: user.Id, TokenId: token.Id, TokenKey: token.Key,
						ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id, UpstreamModelName: modelName},
						UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, ForcePreConsume: true,
						PriceData: types.PriceData{ModelRatio: modelRatio, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
					}
					if tc.fixedPrice {
						info.PriceData.UsePrice = true
						info.PriceData.GroupRatioInfo.GroupRatio = 2
						info.PriceData.ModelPrice = 25 / common.QuotaPerUnit
					}
					var subscription model.UserSubscription
					if tc.subscription {
						plan := model.SubscriptionPlan{Title: "Realtime test plan", DurationUnit: "month", DurationValue: 1}
						require.NoError(t, db.Create(&plan).Error)
						subscription = model.UserSubscription{UserId: user.Id, PlanId: plan.Id, AmountTotal: int64(tc.startingQuota), Status: "active", StartTime: start.Unix(), EndTime: start.Add(time.Hour).Unix()}
						require.NoError(t, db.Create(&subscription).Error)
						info.UserSetting.BillingPreference = "subscription_only"
					}
					require.Nil(t, service.PreConsumeBilling(ctx, 50, info))
					client, upstream := newRealtimeSocketPair(t, &info.ClientWs), newRealtimeSocketPair(t, &info.TargetWs)
					result := make(chan *dto.RealtimeUsage, 1)
					go func() {
						_, usage := OpenaiRealtimeHandler(ctx, info)
						result <- usage
					}()

					for index, count := range tc.responses {
						wireUsage := dto.RealtimeUsage{TotalTokens: count, InputTokens: count, InputTokenDetails: dto.InputTokenDetails{TextTokens: count}}
						event, err := common.Marshal(dto.RealtimeEvent{Type: dto.RealtimeEventTypeResponseDone, Response: &dto.RealtimeResponse{Usage: &wireUsage}})
						require.NoError(t, err)
						require.NoError(t, upstream.WriteMessage(websocket.TextMessage, event))
						if index < len(tc.responses)-1 || !tc.failsOnDone {
							_, forwarded, err := client.ReadMessage()
							require.NoError(t, err)
							assert.JSONEq(t, string(event), string(forwarded))
						}
					}
					if tc.closingDelta {
						require.NoError(t, upstream.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.audio_transcript.delta","delta":"hello"}`)))
						_, _, err := client.ReadMessage()
						require.NoError(t, err)
					}
					if !tc.failsOnDone {
						require.NoError(t, upstream.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second)))
					}

					var usage *dto.RealtimeUsage
					select {
					case usage = <-result:
					case <-time.After(5 * time.Second):
						t.Fatal("Realtime readers did not stop")
					}
					require.NotNil(t, usage)
					assert.Equal(t, tc.wantInput+tc.wantOutput, usage.TotalTokens)
					assert.Equal(t, tc.wantInput, usage.InputTokens)
					assert.Equal(t, tc.wantOutput, usage.OutputTokens)
					assert.Equal(t, tc.wantHeld, info.Billing.GetPreConsumedQuota())

					service.PostWssConsumeQuota(ctx, info, modelName, usage, nil)
					wallet, err := model.GetUserQuota(user.Id, true)
					require.NoError(t, err)
					wantWallet := tc.startingQuota - tc.wantCharge
					if tc.subscription {
						wantWallet = tc.startingQuota
						assert.Empty(t, info.WalletUsageKey)
						require.NoError(t, db.First(&subscription, subscription.Id).Error)
						assert.EqualValues(t, tc.wantCharge, subscription.AmountUsed)
					}
					assert.Equal(t, wantWallet, wallet)
					currentToken, err := model.GetTokenById(token.Id)
					require.NoError(t, err)
					assert.Equal(t, tc.startingQuota-tc.wantCharge, currentToken.RemainQuota)
					var event model.Log
					require.NoError(t, db.Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Take(&event).Error)
					if tc.preCutover {
						assert.Zero(t, event.Quota)
					} else {
						assert.Equal(t, tc.wantCharge, event.Quota)
					}
					if !tc.preCutover && !tc.subscription {
						var operation model.WalletUsageOperation
						require.NoError(t, db.Where("operation_key = ?", info.WalletUsageKey).Take(&operation).Error)
						assert.Positive(t, operation.FinalizedAt)
						assert.Equal(t, tc.wantCharge, operation.Quota)
					}
					assert.Equal(t, tc.wantInput, event.PromptTokens)
					assert.Equal(t, tc.wantOutput, event.CompletionTokens)
				})
			}
		})
	}
}

func realtimeSettlementDB(t *testing.T, dialect string) (*gorm.DB, time.Time) {
	t.Helper()
	var dsn string
	if dialect != "sqlite" {
		// Use a disposable test database. InitDB applies the production schema.
		dsn = os.Getenv("TEST_REALTIME_" + strings.ToUpper(dialect) + "_DSN")
		if dsn == "" {
			t.Skip("Realtime test DSN is not configured")
		}
	}
	t.Setenv("SQL_DSN", dsn)
	t.Setenv("LOG_SQL_DSN", "")
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldSQLitePath, oldMaster := common.SQLitePath, common.IsMasterNode
	oldRedis, oldBatch, oldLog, oldRemind := common.RedisEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.QuotaRemindEnabled
	common.SQLitePath, common.IsMasterNode = ":memory:", true
	common.RedisEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.QuotaRemindEnabled = false, false, true, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMainType, oldLogType)
		common.SQLitePath, common.IsMasterNode = oldSQLitePath, oldMaster
		common.RedisEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.QuotaRemindEnabled = oldRedis, oldBatch, oldLog, oldRemind
	})
	t.Setenv("SQL_MAX_OPEN_CONNS", "1")
	require.NoError(t, model.InitDB())
	db := model.DB
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
	require.NoError(t, model.InitLogDB())
	versionQuery := "SELECT version()"
	if dialect == "sqlite" {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database version: %s", version)
	started := time.Now().Add(-time.Second).Truncate(time.Second)
	require.NoError(t, db.Create(&model.WalletCommissionEpoch{ID: 1, StartedAt: started.Unix()}).Error)
	t.Cleanup(func() {
		assert.NoError(t, db.Delete(&model.WalletCommissionEpoch{}, 1).Error)
		assert.NoError(t, model.InitWalletCommissionEpoch())
	})
	require.NoError(t, model.InitWalletCommissionEpoch())
	return db, started
}

func newRealtimeSocketPair(t *testing.T, relayConn **websocket.Conn) *websocket.Conn {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, req, nil)
		if err == nil {
			accepted <- conn
		}
	}))
	t.Cleanup(server.Close)
	peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = peer.Close() })
	select {
	case *relayConn = <-accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("WebSocket pair did not connect")
	}
	t.Cleanup(func() { _ = (*relayConn).Close() })
	require.NoError(t, peer.SetReadDeadline(time.Now().Add(5*time.Second)))
	return peer
}
