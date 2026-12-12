package router

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const releasedSupportTicketUser = "ticket-upgrade-owner"

func TestSupportTicketRoutes(t *testing.T) {
	for _, test := range []struct {
		name, dsnEnv string
		upgrade      bool
	}{
		{name: "sqlite_fresh"},
		{name: "sqlite_upgrade", dsnEnv: "TEST_TICKET_SQLITE_UPGRADE_PATH", upgrade: true},
		{name: "mysql_fresh", dsnEnv: "TEST_TICKET_MYSQL_DSN"},
		{name: "mysql_upgrade", dsnEnv: "TEST_TICKET_MYSQL_UPGRADE_DSN", upgrade: true},
		{name: "postgres_fresh", dsnEnv: "TEST_TICKET_POSTGRES_DSN"},
		{name: "postgres_upgrade", dsnEnv: "TEST_TICKET_POSTGRES_UPGRADE_DSN", upgrade: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dsn := "local"
			if test.dsnEnv != "" {
				dsn = os.Getenv(test.dsnEnv)
				if dsn == "" {
					t.Skip(test.dsnEnv + " is not configured")
				}
			}
			if strings.HasPrefix(test.name, "sqlite") {
				path := dsn
				if !test.upgrade {
					path = filepath.Join(t.TempDir(), "tickets.db")
				}
				previousPath := common.SQLitePath
				common.SQLitePath = filepath.ToSlash(path) + "?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate"
				t.Cleanup(func() { common.SQLitePath = previousPath })
				dsn = "local"
			}
			verifySupportTicketRoutes(t, dsn, test.upgrade)
		})
	}
}

// External DSNs must point at dedicated test databases. Upgrade inputs are
// initialized by the released binary with the marker user before running this test.
func verifySupportTicketRoutes(t *testing.T, dsn string, upgrade bool) {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	wasMaster, redisEnabled := common.IsMasterNode, common.RedisEnabled
	criticalEnabled, globalEnabled := common.CriticalRateLimitEnable, common.GlobalApiRateLimitEnable
	sessionSecret := common.SessionSecret
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		common.IsMasterNode, common.RedisEnabled = wasMaster, redisEnabled
		common.CriticalRateLimitEnable, common.GlobalApiRateLimitEnable = criticalEnabled, globalEnabled
		common.SessionSecret = sessionSecret
	})
	common.IsMasterNode, common.RedisEnabled = true, false
	common.CriticalRateLimitEnable, common.GlobalApiRateLimitEnable = false, false
	common.SessionSecret = "support-ticket-test-session-secret"
	t.Setenv("SQL_DSN", dsn)
	logDSN := ""
	if strings.HasSuffix(t.Name(), "/sqlite_fresh") {
		logDSN = os.Getenv("TEST_TICKET_LOG_DSN")
	}
	t.Setenv("LOG_SQL_DSN", logDSN)
	startDatabase := func() {
		require.NoError(t, model.InitDB())
		connection, err := model.DB.DB()
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, connection.Close()) })
		require.NoError(t, model.InitLogDB())
		if logDSN != "" {
			logConnection, err := model.LOG_DB.DB()
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, logConnection.Close()) })
			assert.False(t, model.LOG_DB.Migrator().HasTable(&model.SupportTicket{}))
		}
	}
	startDatabase()
	versionQuery := "SELECT version()"
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, model.DB.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database version: %s", version)
	if upgrade {
		var released model.User
		require.NoError(t, model.DB.Where("username = ?", releasedSupportTicketUser).Take(&released).Error)
		assert.Equal(t, "Released support ticket fixture", released.DisplayName)
		assert.Error(t, model.DB.Create(&model.User{Username: released.Username, AffCode: "ticketdupe"}).Error, "the existing username uniqueness must survive")
	}

	owner := model.User{Username: "ticket-owner", AffCode: "tkowner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	other := model.User{Username: "ticket-other", AffCode: "tkother", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	staff := model.User{Username: "ticket-staff", AffCode: "tkstaff", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	for _, account := range []*model.User{&owner, &other, &staff} {
		require.NoError(t, model.DB.Create(account).Error)
	}
	ownerSession, err := service.CreateLoginSession(owner.Id, "test", "", "")
	require.NoError(t, err)
	otherSession, err := service.CreateLoginSession(other.Id, "test", "", "")
	require.NoError(t, err)
	staffSession, err := service.CreateLoginSession(staff.Id, "test", "", "")
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetApiRouter(engine)
	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		engine.ServeHTTP(res, req)
		return res
	}
	const userPath, adminPath = "/api/support-tickets", "/api/admin/support-tickets"

	assert.Equal(t, http.StatusUnauthorized, request(http.MethodGet, userPath, "", "").Code)
	assert.Equal(t, http.StatusForbidden, request(http.MethodGet, adminPath, otherSession.AccessToken, "").Code)
	rawPAT := model.AccessTokenPrefix + "support-ticket-fixture"
	pat := model.UserAccessToken{Name: "Ticket fixture", TokenHash: model.AccessTokenFingerprint(rawPAT)}
	require.NoError(t, pat.SetScopes([]string{"profile:read"}))
	require.NoError(t, model.CreateUserAccessToken(owner.Id, &pat, 10))
	assert.Equal(t, http.StatusForbidden, request(http.MethodGet, userPath, rawPAT, "").Code)

	requestPath := userPath + "/requests"
	assert.Equal(t, http.StatusUnauthorized, request(http.MethodGet, requestPath, "", "").Code)
	assert.Equal(t, http.StatusForbidden, request(http.MethodGet, requestPath, rawPAT, "").Code)
	assert.Equal(t, http.StatusBadRequest, request(http.MethodGet, requestPath+"?p=0", ownerSession.AccessToken, "").Code)

	logs := []model.Log{{UserId: owner.Id, Type: model.LogTypeError, RequestId: "request-1", CreatedAt: 100}}
	for i := 2; i <= 21; i++ {
		logs = append(logs, model.Log{UserId: owner.Id, Type: model.LogTypeConsume, RequestId: fmt.Sprintf("request-%d", i), CreatedAt: int64(100 + i), ModelName: "example-model", Content: "private diagnostic"})
	}
	logs = append(logs,
		model.Log{UserId: owner.Id, Type: model.LogTypeTopup, RequestId: "other-log", CreatedAt: 200},
		model.Log{UserId: owner.Id, Type: model.LogTypeError, CreatedAt: 201},
		model.Log{UserId: other.Id, Type: model.LogTypeError, RequestId: "other-account", CreatedAt: 202},
	)
	require.NoError(t, model.LOG_DB.Create(&logs).Error)
	type requestOptions struct {
		Items   []map[string]any `json:"items"`
		HasMore bool             `json:"has_more"`
	}
	available := readSupportTicketResponse[requestOptions](t, request(http.MethodGet, requestPath, ownerSession.AccessToken, ""))
	require.Len(t, available.Items, 20)
	assert.True(t, available.HasMore)
	assert.Equal(t, map[string]any{"request_id": "request-21", "created_at": float64(121), "model_name": "example-model", "type": float64(model.LogTypeConsume)}, available.Items[0])
	earlier := readSupportTicketResponse[requestOptions](t, request(http.MethodGet, requestPath+"?p=2", ownerSession.AccessToken, ""))
	require.Len(t, earlier.Items, 1)
	assert.Equal(t, "request-1", earlier.Items[0]["request_id"])
	assert.False(t, earlier.HasMore)
	noMore := readSupportTicketResponse[requestOptions](t, request(http.MethodGet, requestPath+"?p=2", otherSession.AccessToken, ""))
	assert.Equal(t, []map[string]any{}, noMore.Items)

	filtered := readSupportTicketResponse[requestOptions](t, request(http.MethodGet, requestPath+"?request_id=%20request-1%20", ownerSession.AccessToken, ""))
	assert.Equal(t, earlier.Items, filtered.Items)
	assert.False(t, filtered.HasMore)
	assert.Equal(t, http.StatusBadRequest, request(http.MethodGet, requestPath+"?request_id="+strings.Repeat("a", 129), ownerSession.AccessToken, "").Code)

	require.NoError(t, model.LOG_DB.Create(&model.Log{UserId: other.Id, Type: model.LogTypeError, RequestId: "REQUEST-1"}).Error)
	requestLogs := readSupportTicketResponse[struct {
		Items []model.Log `json:"items"`
	}](t, request(http.MethodGet, "/api/log/?request_id=request-1", staffSession.AccessToken, ""))
	require.Len(t, requestLogs.Items, 1)
	assert.Equal(t, "request-1", requestLogs.Items[0].RequestId)

	require.NoError(t, model.LOG_DB.Create(&model.Log{UserId: owner.Id, Type: model.LogTypeError, RequestId: "ReQuEsT-1", CreatedAt: 203}).Error)
	for _, id := range []string{"other-account", "other-log", "request", "REQUEST-1"} {
		t.Run("no match for "+id, func(t *testing.T) {
			filtered := readSupportTicketResponse[requestOptions](t, request(http.MethodGet, requestPath+"?request_id="+id, ownerSession.AccessToken, ""))
			assert.Empty(t, filtered.Items)
			assert.False(t, filtered.HasMore)
		})
	}

	for _, rejected := range []struct{ category, requestID string }{
		{"api_error", "other-account"}, {"api_error", "other-log"}, {"api_error", "missing"},
		{"api_error", "REQUEST-1"}, {"account", "request-1"},
	} {
		body := fmt.Sprintf(`{"category":%q,"subject":"Report","body":"Details","request_id":%q}`, rejected.category, rejected.requestID)
		response := request(http.MethodPost, userPath, ownerSession.AccessToken, body)
		assert.Equal(t, http.StatusBadRequest, response.Code)
		assert.Contains(t, response.Body.String(), "Select a request from your usage logs")
	}

	for _, body := range []string{
		`{"category":"invalid","subject":"API error","body":"Details"}`,
		`{"category":"api_error","body":"  "}`,
		`{"category":"api_error","subject":"API error","body":"Details","user_id":2}`,
		`{"category":"api_error","subject":"API error","body":"Details","request_id":"with spaces"}`,
		`{"category":"api_error","subject":"API error","body":"\u0000"}`,
	} {
		assert.Equal(t, http.StatusBadRequest, request(http.MethodPost, userPath, ownerSession.AccessToken, body).Code)
	}
	oversized := `{"category":"api_error","subject":"API error","body":"` + strings.Repeat("a", 65536) + `"}`
	assert.Equal(t, http.StatusRequestEntityTooLarge, request(http.MethodPost, userPath, ownerSession.AccessToken, oversized).Code)

	ticket := readSupportTicketResponse[model.SupportTicket](t, request(http.MethodPost, userPath, ownerSession.AccessToken,
		`{"category":"api_error","request_id":"request-1","body":"  模型报错 🧪\nPlease check.  "}`))
	assert.Equal(t, owner.Id, ticket.UserId)
	assert.Equal(t, "模型报错 🧪 Please check.", ticket.Subject)
	assert.Equal(t, "request-1", ticket.RequestId)
	assert.Equal(t, model.SupportTicketPending, ticket.Status)

	path := fmt.Sprintf("%s/%d", userPath, ticket.Id)
	staffPath := fmt.Sprintf("%s/%d", adminPath, ticket.Id)
	for _, unauthorized := range []struct{ method, path, body string }{
		{http.MethodGet, path, ""},
		{http.MethodPost, path + "/messages", `{"body":"Other account reply"}`},
		{http.MethodPatch, path + "/status", `{"action":"close"}`},
	} {
		response := request(unauthorized.method, unauthorized.path, otherSession.AccessToken, unauthorized.body)
		assert.Equal(t, http.StatusNotFound, response.Code)
		assert.NotContains(t, response.Body.String(), ticket.Subject)
	}
	otherList := readSupportTicketResponse[struct {
		Items []model.SupportTicket `json:"items"`
	}](t, request(http.MethodGet, userPath, otherSession.AccessToken, ""))
	assert.Equal(t, []model.SupportTicket{}, otherList.Items)
	staffList := readSupportTicketResponse[struct {
		Items []model.SupportTicket `json:"items"`
		Total int                   `json:"total"`
	}](t, request(http.MethodGet, adminPath+"?category=api_error&status=pending&p=1&page_size=1", staffSession.AccessToken, ""))
	require.Len(t, staffList.Items, 1)
	assert.Equal(t, ticket.Id, staffList.Items[0].Id)
	assert.Equal(t, 1, staffList.Total)
	linked := readSupportTicketResponse[*model.SupportTicketRequest](t, request(http.MethodGet, staffPath+"/request", staffSession.AccessToken, ""))
	require.NotNil(t, linked)
	assert.Equal(t, ticket.RequestId, linked.RequestId)
	assert.Equal(t, http.StatusNotFound, request(http.MethodGet, path+"/request", otherSession.AccessToken, "").Code)
	assert.Equal(t, http.StatusForbidden, request(http.MethodPatch, path+"/status", ownerSession.AccessToken, `{"action":"complete"}`).Code)
	assert.Equal(t, http.StatusBadRequest, request(http.MethodGet, userPath+"?page_size=-1", ownerSession.AccessToken, "").Code)
	assert.Equal(t, http.StatusBadRequest, request(http.MethodGet, path+"?before=1&after=1", ownerSession.AccessToken, "").Code)

	first := readSupportTicketResponse[model.SupportTicketDetail](t, request(http.MethodGet, path, ownerSession.AccessToken, ""))
	require.Len(t, first.Messages, 1)
	assert.Equal(t, "模型报错 🧪\nPlease check.", first.Messages[0].Body)
	assert.Equal(t, "user", first.Messages[0].SenderRole)
	assert.Equal(t, owner.Username, first.Messages[0].SenderName)
	assert.False(t, first.HasMore)

	longDescription := strings.Repeat("🧪", 125)
	longReport := readSupportTicketResponse[model.SupportTicket](t, request(http.MethodPost, userPath, ownerSession.AccessToken,
		`{"category":"report","body":"`+longDescription+`"}`))
	assert.Equal(t, model.SupportTicketCategory("report"), longReport.Category)
	assert.Equal(t, strings.Repeat("🧪", 119)+"…", longReport.Subject)
	for _, view := range []struct{ path, token string }{
		{userPath, ownerSession.AccessToken}, {adminPath, staffSession.AccessToken},
	} {
		reports := readSupportTicketResponse[struct {
			Items []model.SupportTicket `json:"items"`
		}](t, request(http.MethodGet, view.path+"?category=report", view.token, ""))
		require.Len(t, reports.Items, 1)
		assert.Equal(t, longReport.Id, reports.Items[0].Id)
	}
	longDetail := readSupportTicketResponse[model.SupportTicketDetail](t, request(http.MethodGet,
		fmt.Sprintf("%s/%d", userPath, longReport.Id), ownerSession.AccessToken, ""))
	require.Len(t, longDetail.Messages, 1)
	assert.Equal(t, longDescription, longDetail.Messages[0].Body)

	staffReply := readSupportTicketResponse[model.SupportTicketMessage](t, request(http.MethodPost, staffPath+"/messages", staffSession.AccessToken, `{"body":"We are looking into it."}`))
	assert.Equal(t, "support", staffReply.SenderRole)
	assert.Equal(t, staff.Username, staffReply.SenderName)
	var replyAudit model.AuditLog
	require.NoError(t, model.LOG_DB.Where("user_id = ? AND route = ?", staff.Id, adminPath+"/:id/messages").Take(&replyAudit).Error)
	assert.True(t, replyAudit.Success)
	auditJSON, err := common.Marshal(replyAudit)
	require.NoError(t, err)
	assert.NotContains(t, string(auditJSON), staffReply.Body)

	// Existing messages, activity times and their unique cursor survive a second startup.
	for _, legacy := range []struct {
		id     int
		status string
	}{{ticket.Id, "waiting_user"}, {longReport.Id, "waiting_support"}} {
		require.NoError(t, model.DB.Model(&model.SupportTicket{}).Where("id = ?", legacy.id).UpdateColumn("status", legacy.status).Error)
	}
	startDatabase()
	var migratedPending model.SupportTicket
	require.NoError(t, model.DB.First(&migratedPending, longReport.Id).Error)
	assert.Equal(t, model.SupportTicketPending, migratedPending.Status)
	assert.Equal(t, longReport.UpdatedAt, migratedPending.UpdatedAt)
	for _, index := range []string{"idx_support_tickets_activity", "idx_support_tickets_owner_activity", "idx_support_tickets_status_activity"} {
		assert.True(t, model.DB.Migrator().HasIndex(&model.SupportTicket{}, index))
	}
	updated := readSupportTicketResponse[model.SupportTicketDetail](t, request(http.MethodGet, path+"?after=1", ownerSession.AccessToken, ""))
	assert.Equal(t, model.SupportTicketInProgress, updated.Ticket.Status)
	assert.Equal(t, []model.SupportTicketMessage{staffReply}, updated.Messages)

	awaitingReplyCount := func(path, token string) int {
		t.Helper()
		counts := readSupportTicketResponse[struct {
			AwaitingReply *int `json:"awaiting_reply"`
		}](t, request(http.MethodGet, path+"/counts", token, ""))
		require.NotNil(t, counts.AwaitingReply)
		return *counts.AwaitingReply
	}
	assert.Equal(t, 1, awaitingReplyCount(userPath, ownerSession.AccessToken))
	assert.Zero(t, awaitingReplyCount(userPath, otherSession.AccessToken))
	assert.Equal(t, 1, awaitingReplyCount(adminPath, staffSession.AccessToken))
	longStaffPath := fmt.Sprintf("%s/%d", adminPath, longReport.Id)
	_ = readSupportTicketResponse[model.SupportTicket](t, request(http.MethodPatch, longStaffPath+"/status", staffSession.AccessToken, `{"action":"start"}`))
	assert.Zero(t, awaitingReplyCount(adminPath, staffSession.AccessToken))
	longPath := fmt.Sprintf("%s/%d", userPath, longReport.Id)
	_ = readSupportTicketResponse[model.SupportTicketMessage](t, request(http.MethodPost, longPath+"/messages", ownerSession.AccessToken, `{"body":"Adding another detail"}`))
	assert.Equal(t, 1, awaitingReplyCount(adminPath, staffSession.AccessToken))
	_ = readSupportTicketResponse[model.SupportTicketMessage](t, request(http.MethodPost, longStaffPath+"/messages", staffSession.AccessToken, `{"body":"Please confirm"}`))
	assert.Equal(t, 2, awaitingReplyCount(userPath, ownerSession.AccessToken))
	assert.Zero(t, awaitingReplyCount(adminPath, staffSession.AccessToken))
	_ = readSupportTicketResponse[model.SupportTicketMessage](t, request(http.MethodPost, longPath+"/messages", ownerSession.AccessToken, `{"body":"Confirmed"}`))
	assert.Equal(t, 1, awaitingReplyCount(userPath, ownerSession.AccessToken))
	assert.Equal(t, 1, awaitingReplyCount(adminPath, staffSession.AccessToken))
	completed := readSupportTicketResponse[model.SupportTicket](t, request(http.MethodPatch, staffPath+"/status", staffSession.AccessToken, `{"action":"complete"}`))
	assert.Equal(t, model.SupportTicketCompleted, completed.Status)
	assert.Equal(t, 1, awaitingReplyCount(userPath, ownerSession.AccessToken))
	assert.Equal(t, 1, awaitingReplyCount(adminPath, staffSession.AccessToken))
	readPath := path + "/completion-read"
	readFirstCompletion := `{"version":1}`
	assert.Equal(t, http.StatusNotFound, request(http.MethodPatch, readPath, otherSession.AccessToken, readFirstCompletion).Code)
	assert.Equal(t, http.StatusNotFound, request(http.MethodPatch, readPath, staffSession.AccessToken, readFirstCompletion).Code)
	assert.Equal(t, http.StatusForbidden, request(http.MethodPatch, readPath, rawPAT, readFirstCompletion).Code)
	assert.Equal(t, http.StatusBadRequest, request(http.MethodPatch, readPath, ownerSession.AccessToken, `{}`).Code)

	ownerDetail := readSupportTicketResponse[struct {
		Completion *int64 `json:"unread_completion_version"`
	}](t, request(http.MethodGet, path+"?after=2", ownerSession.AccessToken, ""))
	require.NotNil(t, ownerDetail.Completion)
	assert.EqualValues(t, 1, *ownerDetail.Completion)
	assert.Equal(t, 1, awaitingReplyCount(userPath, ownerSession.AccessToken), "fetching details does not acknowledge them")
	for range 2 {
		_ = readSupportTicketResponse[any](t, request(http.MethodPatch, readPath, ownerSession.AccessToken, readFirstCompletion))
	}
	assert.Zero(t, awaitingReplyCount(userPath, ownerSession.AccessToken))
	assert.Equal(t, http.StatusConflict, request(http.MethodPost, path+"/messages", ownerSession.AccessToken, `{"body":"Completed ticket reply"}`).Code)

	// A newer completion must still notify the owner, even without another message.
	_ = readSupportTicketResponse[model.SupportTicket](t, request(http.MethodPatch, path+"/status", ownerSession.AccessToken, `{"action":"reopen"}`))
	_ = readSupportTicketResponse[model.SupportTicket](t, request(http.MethodPatch, staffPath+"/status", staffSession.AccessToken, `{"action":"complete"}`))
	_ = readSupportTicketResponse[any](t, request(http.MethodPatch, readPath, ownerSession.AccessToken, readFirstCompletion))
	assert.Equal(t, 1, awaitingReplyCount(userPath, ownerSession.AccessToken), "an older acknowledgment cannot clear a newer completion")
	_ = readSupportTicketResponse[any](t, request(http.MethodPatch, readPath, ownerSession.AccessToken, `{"version":2}`))
	assert.Zero(t, awaitingReplyCount(userPath, ownerSession.AccessToken))
	resumed := readSupportTicketResponse[model.SupportTicket](t, request(http.MethodPatch, path+"/status", ownerSession.AccessToken, `{"action":"reopen"}`))
	assert.Equal(t, model.SupportTicketPending, resumed.Status)
	started := readSupportTicketResponse[model.SupportTicket](t, request(http.MethodPatch, staffPath+"/status", staffSession.AccessToken, `{"action":"start"}`))
	assert.Equal(t, model.SupportTicketInProgress, started.Status)

	closed := readSupportTicketResponse[model.SupportTicket](t, request(http.MethodPatch, path+"/status", ownerSession.AccessToken, `{"action":"close"}`))
	assert.Equal(t, model.SupportTicketClosed, closed.Status)
	assert.Equal(t, http.StatusConflict, request(http.MethodPost, staffPath+"/messages", staffSession.AccessToken, `{"body":"Closed ticket reply"}`).Code)
	closedDetail := readSupportTicketResponse[model.SupportTicketDetail](t, request(http.MethodGet, path+"?after=2", ownerSession.AccessToken, ""))
	assert.Equal(t, model.SupportTicketClosed, closedDetail.Ticket.Status)
	assert.Equal(t, []model.SupportTicketMessage{}, closedDetail.Messages)
	reopened := readSupportTicketResponse[model.SupportTicket](t, request(http.MethodPatch, staffPath+"/status", staffSession.AccessToken, `{"action":"reopen"}`))
	assert.Equal(t, model.SupportTicketPending, reopened.Status)
	assert.Equal(t, 1, awaitingReplyCount(adminPath, staffSession.AccessToken))

	// Catch-up must return the earliest unread page, even if many replies
	// accumulated while the detail page was hidden.
	ownerActor := model.SupportTicketActor{UserId: owner.Id}
	for number := 3; number <= 53; number++ {
		_, err := model.ReplyToSupportTicket(context.Background(), ownerActor, ticket.Id, fmt.Sprintf("Message %d", number))
		require.NoError(t, err)
	}
	latest := readSupportTicketResponse[model.SupportTicketDetail](t, request(http.MethodGet, path, ownerSession.AccessToken, ""))
	require.Len(t, latest.Messages, 50)
	assert.EqualValues(t, 4, latest.Messages[0].Sequence)
	assert.True(t, latest.HasMore)
	history := readSupportTicketResponse[model.SupportTicketDetail](t, request(http.MethodGet, path+"?before=4", ownerSession.AccessToken, ""))
	require.Len(t, history.Messages, 3)
	assert.EqualValues(t, 1, history.Messages[0].Sequence)
	assert.EqualValues(t, 3, history.Messages[2].Sequence)
	assert.False(t, history.HasMore)
	catchUp := readSupportTicketResponse[model.SupportTicketDetail](t, request(http.MethodGet, path+"?after=2", ownerSession.AccessToken, ""))
	require.Len(t, catchUp.Messages, 50)
	assert.EqualValues(t, 3, catchUp.Messages[0].Sequence)
	assert.EqualValues(t, 52, catchUp.Messages[49].Sequence)
	assert.True(t, catchUp.HasMore)

	// Competing replies and a close must commit in a single order. If a reply
	// loses to closing, no reserved sequence or message may be left behind.
	start := make(chan struct{})
	results := make(chan int, 3)
	for range 2 {
		go func() {
			<-start
			results <- request(http.MethodPost, path+"/messages", ownerSession.AccessToken, `{"body":"Concurrent reply"}`).Code
		}()
	}
	go func() {
		<-start
		results <- request(http.MethodPatch, staffPath+"/status", staffSession.AccessToken, `{"action":"close"}`).Code
	}()
	close(start)
	successes := 0
	for range 3 {
		code := <-results
		assert.Contains(t, []int{http.StatusOK, http.StatusConflict}, code)
		if code == http.StatusOK {
			successes++
		}
	}
	caughtUp := readSupportTicketResponse[model.SupportTicketDetail](t, request(http.MethodGet, path+"?after=52", ownerSession.AccessToken, ""))
	assert.Equal(t, model.SupportTicketClosed, caughtUp.Ticket.Status)
	require.Len(t, caughtUp.Messages, successes)
	for index, message := range caughtUp.Messages {
		assert.EqualValues(t, 53+index, message.Sequence)
	}
	assert.False(t, caughtUp.HasMore)
	duplicate := model.SupportTicketMessage{TicketId: ticket.Id, Sequence: 1, SenderId: owner.Id, SenderRole: "user", Body: "duplicate", CreatedAt: ticket.CreatedAt}
	assert.Error(t, model.DB.Create(&duplicate).Error, "message sequences are unique within a ticket")

	// Completion also requires attention when the last message came from the owner.
	_ = readSupportTicketResponse[model.SupportTicket](t, request(http.MethodPatch, longStaffPath+"/status", staffSession.AccessToken, `{"action":"complete"}`))
	assert.Equal(t, 1, awaitingReplyCount(userPath, ownerSession.AccessToken))
	assert.Zero(t, awaitingReplyCount(adminPath, staffSession.AccessToken))

	// Rows completed before acknowledgments existed have version zero after migration.
	require.NoError(t, model.DB.Model(&model.SupportTicket{}).Where("id = ?", longReport.Id).UpdateColumn("completion_version", 0).Error)
	assert.Equal(t, 1, awaitingReplyCount(userPath, ownerSession.AccessToken))
	legacyCompletion := readSupportTicketResponse[model.SupportTicketDetail](t, request(http.MethodGet, longPath, ownerSession.AccessToken, ""))
	require.NotNil(t, legacyCompletion.UnreadCompletionVersion)
	assert.Zero(t, *legacyCompletion.UnreadCompletionVersion)
	_ = readSupportTicketResponse[any](t, request(http.MethodPatch, longPath+"/completion-read", ownerSession.AccessToken, `{"version":0}`))
	assert.Zero(t, awaitingReplyCount(userPath, ownerSession.AccessToken))
	openedCompletion := readSupportTicketResponse[model.SupportTicketDetail](t, request(http.MethodGet, longPath, ownerSession.AccessToken, ""))
	assert.Nil(t, openedCompletion.UnreadCompletionVersion)
	assert.Equal(t, legacyCompletion.Ticket.UpdatedAt, openedCompletion.Ticket.UpdatedAt)

	_, err = model.RevokeUserSession(owner.Id, ownerSession.Session.SID, "test")
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, request(http.MethodGet, path, ownerSession.AccessToken, "").Code)
}

func readSupportTicketResponse[T any](t *testing.T, res *httptest.ResponseRecorder) T {
	t.Helper()
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var envelope struct {
		Success bool `json:"success"`
		Data    T    `json:"data"`
	}
	require.NoError(t, common.Unmarshal(res.Body.Bytes(), &envelope))
	require.True(t, envelope.Success, res.Body.String())
	return envelope.Data
}
