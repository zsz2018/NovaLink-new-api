package router

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// accessTokenExemptRoutes are /api routes that never reach dashboard
// authentication, so a personal access token has no rule to satisfy there.
var accessTokenExemptRoutes = []string{
	// Anonymous pages and setup.
	"GET /api/setup",
	"POST /api/setup",
	"GET /api/status",
	"GET /api/uptime/status",
	"GET /api/notice",
	"GET /api/user-agreement",
	"GET /api/privacy-policy",
	"GET /api/about",
	"GET /api/docs",
	"GET /api/docs/:slug",
	"GET /api/home_page_content",
	"GET /api/ratio_config",
	"GET /api/user/groups",

	// Anonymous account entry points.
	"GET /api/verification",
	"GET /api/reset_password",
	"POST /api/user/reset",
	"POST /api/user/register",
	"GET /api/user/login/encryption-key",
	"POST /api/user/login",
	"POST /api/user/login/2fa",
	"POST /api/user/login/verify",
	"POST /api/user/login/passkey/begin",
	"POST /api/user/login/passkey/finish",
	"POST /api/user/passkey/login/begin",
	"POST /api/user/passkey/login/finish",
	"GET /api/oauth/wechat",
	"GET /api/oauth/telegram/login",
	"GET /api/oauth/telegram/bind/:flow_token",

	// Browser session cookie endpoints.
	"POST /api/user/auth/refresh",
	"POST /api/user/auth/logout",

	// Payment callbacks.
	"POST /api/alipay-direct/notify",
	"POST /api/stripe/webhook",
	"POST /api/creem/webhook",
	"POST /api/waffo/webhook",
	"POST /api/waffo-pancake/webhook/:env",
	"GET /api/user/epay/notify",
	"POST /api/user/epay/notify",
	"GET /api/subscription/epay/notify",
	"POST /api/subscription/epay/notify",
	"GET /api/subscription/epay/return",
	"POST /api/subscription/epay/return",

	// Browser bridge uses one-time pairing and its own restricted device tokens.
	"OPTIONS /api/upstream_monitor/bridge/*path",
	"POST /api/upstream_monitor/bridge/pair",
	"POST /api/upstream_monitor/bridge/restart",
	"POST /api/upstream_monitor/bridge/poll",
	"POST /api/upstream_monitor/bridge/jobs/:id/events",
	"POST /api/upstream_monitor/bridge/jobs/:id/flow",
	"POST /api/upstream_monitor/bridge/jobs/:id/result",
	"POST /api/upstream_monitor/bridge/jobs/:id/ai/models",
	"POST /api/upstream_monitor/bridge/jobs/:id/ai/generate",

	// API key authentication (TokenAuthReadOnly).
	"GET /api/usage/token/",
	"GET /api/log/token",
}

// accessTokenHelperRoutes are declared through handlePermissionRoute outside
// channelPermissionRoutes.
var accessTokenHelperRoutes = map[string]authz.Permission{
	"GET /api/task_plugin_options": authz.TaskPluginBind,
	"GET /api/audit":               authz.AuditRead,
}

func newAccessTokenScopeTestEngine(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	// A permission route that is also in the static table panics here.
	require.NotPanics(t, func() {
		SetApiRouter(engine)
		SetDashboardRouter(engine)
		SetRelayRouter(engine)
		SetTaskPluginProtocolRouter(engine)
		SetVideoRouter(engine)
		SetTaskRouter(engine)
	})
	return engine
}

func TestAccessTokenRouteRulesCoverEveryDashboardRoute(t *testing.T) {
	engine := newAccessTokenScopeTestEngine(t)
	exempt := map[string]bool{}
	for _, key := range accessTokenExemptRoutes {
		exempt[key] = true
	}
	registered := map[string]bool{}
	panel := map[string]bool{}
	for _, route := range engine.Routes() {
		if !strings.HasPrefix(route.Path, "/api/") && !strings.HasPrefix(route.Path, "/pg/") {
			continue
		}
		key := route.Method + " " + route.Path
		registered[key] = true
		if !exempt[key] {
			panel[key] = true
		}
	}
	for _, key := range accessTokenExemptRoutes {
		assert.True(t, registered[key], "exempt route %s is no longer registered", key)
	}

	declared := map[string]int{}
	for _, key := range middleware.AccessTokenRouteRuleKeys() {
		declared[key]++
	}
	for key := range panel {
		assert.Equal(t, 1, declared[key], "panel route %s must be declared exactly once", key)
	}
	for key := range declared {
		assert.True(t, panel[key], "declared route %s is not a registered panel route", key)
	}

	permissionRoutes := map[string]authz.Permission{}
	for _, route := range channelPermissionRoutes {
		permissionRoutes[route.method+" "+joinPaths("/api/channel", route.path)] = route.permission
	}
	for key, permission := range accessTokenHelperRoutes {
		permissionRoutes[key] = permission
	}
	for key, permission := range permissionRoutes {
		rule, ok := middleware.AccessTokenRouteRule(key)
		require.True(t, ok, key)
		assert.Equal(t, "scope", rule.Kind(), key)
		assert.Equal(t, service.AccessTokenScopeOf(permission), rule.Scope(), key)
	}
	for _, key := range []string{
		"GET /api/upstream_monitor/browser_setup",
		"GET /api/upstream_monitor/jobs",
		"GET /api/upstream_monitor/snapshots",
		"GET /api/upstream_monitor/snapshots/:id",
		"GET /api/upstream_monitor/model_sync/history",
		"GET /api/upstream_monitor/model_sync/retention",
		"PUT /api/upstream_monitor/model_sync/retention",
		"POST /api/upstream_monitor/model_sync/history/cleanup",
	} {
		rule, ok := middleware.AccessTokenRouteRule(key)
		require.True(t, ok, key)
		assert.Equal(t, "session", rule.Kind(), key)
	}
}

func TestMonitorModelSyncRetentionRequiresRootSession(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.UserSession{}, &model.UserAccessToken{}, &model.AuditLog{}, &model.MonitorConfiguration{}, &model.MonitorModelSyncEvent{}))
	root := model.User{Username: "retention-root", AffCode: "retentionroot", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	admin := model.User{Username: "retention-admin", AffCode: "retentionadmin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, model.DB.Create(&root).Error)
	require.NoError(t, model.DB.Create(&admin).Error)
	rootSession, err := service.CreateLoginSession(root.Id, "test", "", "")
	require.NoError(t, err)
	adminSession, err := service.CreateLoginSession(admin.Id, "test", "", "")
	require.NoError(t, err)
	pat := model.AccessTokenPrefix + "monitor-retention-test-token"
	grant := model.UserAccessToken{Name: "Monitor retention fixture", TokenHash: model.AccessTokenFingerprint(pat)}
	require.NoError(t, grant.SetScopes([]string{"option:write"}))
	require.NoError(t, model.CreateUserAccessToken(root.Id, &grant, 10))

	engine := gin.New()
	engine.Use(middleware.RequestId())
	SetApiRouter(engine)
	request := func(method, suffix, credential, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/upstream_monitor/model_sync/"+suffix, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if credential != "" {
			req.Header.Set("Authorization", "Bearer "+credential)
		}
		res := httptest.NewRecorder()
		engine.ServeHTTP(res, req)
		return res
	}
	for _, route := range []struct{ method, suffix, body string }{
		{http.MethodGet, "retention", ""},
		{http.MethodPut, "retention", `{"automatic":true,"mode":"count","value":2}`},
		{http.MethodPost, "history/cleanup", `{"mode":"count","value":1}`},
	} {
		assert.Equal(t, http.StatusUnauthorized, request(route.method, route.suffix, "", route.body).Code, route)
		assert.Equal(t, http.StatusForbidden, request(route.method, route.suffix, adminSession.AccessToken, route.body).Code, route)
		res := request(route.method, route.suffix, pat, route.body)
		assert.Equal(t, http.StatusForbidden, res.Code, route)
		assert.Contains(t, res.Body.String(), "AUTH_SESSION_REQUIRED")
	}
	for _, tc := range []struct{ method, suffix, body, data string }{
		{http.MethodGet, "retention", "", `{"automatic":false,"mode":"age","value":30}`},
		{http.MethodPut, "retention", `{"automatic":false,"mode":"count","value":2}`, `{"automatic":false,"mode":"count","value":2}`},
		{http.MethodPost, "history/cleanup", `{"mode":"age","value":30}`, `{"deleted":0}`},
		{http.MethodGet, "retention", "", `{"automatic":false,"mode":"count","value":2}`},
	} {
		res := request(tc.method, tc.suffix, rootSession.AccessToken, tc.body)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		assert.JSONEq(t, `{"success":true,"message":"","data":`+tc.data+`}`, res.Body.String())
	}
	res := request(http.MethodPut, "retention", rootSession.AccessToken, `{"mode":"age","value":30}`)
	assert.Equal(t, http.StatusBadRequest, res.Code)
	assert.Contains(t, res.Body.String(), `"message_key":"Invalid model sync history retention rule"`)
}

func TestAlipayDirectMerchantLifecycleRequiresRootSession(t *testing.T) {
	setupRelayRouterTestDB(t)
	primaryLog := model.LOG_DB
	t.Setenv("LOG_SQL_DSN", "local")
	common.SQLitePath = filepath.Join(t.TempDir(), "audit.db")
	require.NoError(t, model.InitLogDB())
	logDB, err := model.LOG_DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.NoError(t, logDB.Close())
		model.LOG_DB = primaryLog
	})
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.AuditLog{}))
	require.NoError(t, model.DB.AutoMigrate(&model.UserSession{}, &model.UserAccessToken{}, &model.AlipayDirectSettings{},
		&model.AlipayDirectMerchant{}, &model.AlipayDirectCredentials{}, &model.AlipayDirectOrder{}))
	root := model.User{Username: "alipay-root", AffCode: "alipayroot", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	admin := model.User{Username: "alipay-admin", AffCode: "alipayadmin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, model.DB.Create(&root).Error)
	require.NoError(t, model.DB.Create(&admin).Error)
	rootSession, err := service.CreateLoginSession(root.Id, "test", "", "")
	require.NoError(t, err)
	adminSession, err := service.CreateLoginSession(admin.Id, "test", "", "")
	require.NoError(t, err)
	pat := model.AccessTokenPrefix + "alipay-lifecycle-test-token"
	grant := model.UserAccessToken{Name: "Alipay fixture", TokenHash: model.AccessTokenFingerprint(pat)}
	require.NoError(t, grant.SetScopes([]string{"option:write"}))
	require.NoError(t, model.CreateUserAccessToken(root.Id, &grant, 10))

	engine := gin.New()
	engine.Use(middleware.RequestId())
	SetApiRouter(engine)
	for _, route := range []struct{ method, suffix string }{
		{http.MethodDelete, ""}, {http.MethodPost, "/restore"},
	} {
		for _, tc := range []struct {
			name, credential, response string
			status                     int
		}{
			{"anonymous", "", "", http.StatusUnauthorized},
			{"admin", adminSession.AccessToken, "", http.StatusForbidden},
			{"root access token", pat, "AUTH_SESSION_REQUIRED", http.StatusForbidden},
			{"root session", rootSession.AccessToken, "Invalid parameters", http.StatusOK},
		} {
			t.Run(route.method+"/"+tc.name, func(t *testing.T) {
				// The root session reaches the handler, which rejects this invalid ID.
				req := httptest.NewRequest(route.method, "/api/option/alipay-direct/merchants/0"+route.suffix, nil)
				if tc.credential != "" {
					req.Header.Set("Authorization", "Bearer "+tc.credential)
				}
				res := httptest.NewRecorder()
				engine.ServeHTTP(res, req)
				assert.Equal(t, tc.status, res.Code)
				if tc.response != "" {
					assert.Contains(t, res.Body.String(), tc.response)
				}
			})
		}
	}

	used := model.AlipayDirectMerchant{Alias: "historical", AppId: "111", SellerId: "222", Mode: model.AlipayDirectModePage, Enabled: true}
	unused := model.AlipayDirectMerchant{Alias: "unused", AppId: "112", SellerId: "222", Mode: model.AlipayDirectModePage, Enabled: true}
	require.NoError(t, model.DB.Create(&used).Error)
	require.NoError(t, model.DB.Create(&unused).Error)
	require.NoError(t, model.DB.Create(&model.AlipayDirectOrder{MerchantId: used.Id, TradeNo: "history", Status: model.AlipayDirectStatusClosed}).Error)
	for _, tc := range []struct {
		method, suffix, data, auditAction string
		merchantID                        int
	}{
		{http.MethodDelete, "", `{"archived":true}`, "alipay_direct_merchant_archived", used.Id},
		{http.MethodPost, "/restore", "null", "alipay_direct_merchant_restored", used.Id},
		{http.MethodDelete, "", `{"archived":false}`, "alipay_direct_merchant_deleted", unused.Id},
	} {
		req := httptest.NewRequest(tc.method, "/api/option/alipay-direct/merchants/"+strconv.Itoa(tc.merchantID)+tc.suffix, nil)
		req.Header.Set("Authorization", "Bearer "+rootSession.AccessToken)
		res := httptest.NewRecorder()
		engine.ServeHTTP(res, req)
		require.Equal(t, http.StatusOK, res.Code)
		assert.JSONEq(t, `{"success":true,"message":"","data":`+tc.data+`}`, res.Body.String())
		var events []model.AuditLog
		require.NoError(t, model.LOG_DB.Where("request_id = ?", res.Header().Get(common.RequestIdKey)).Find(&events).Error)
		require.Len(t, events, 1)
		event := events[0]
		assert.Equal(t, tc.auditAction, event.Action)
		assert.Equal(t, root.Id, event.UserId)
		assert.Equal(t, "session", event.AuthMethod)
		require.NotNil(t, event.Other.Op)
		params, err := common.Marshal(event.Other.Op.Params)
		require.NoError(t, err)
		assert.JSONEq(t, `{"merchant_id":`+strconv.Itoa(tc.merchantID)+`}`, string(params))
	}
}

func TestDashboardPerfMetricsRequiresAdminReadAccess(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.UserAccessToken{}, &model.AuditLog{}, &model.PerfMetric{}))
	engine := gin.New()
	SetApiRouter(engine)
	for _, tc := range []struct {
		name, scope string
		role, want  int
	}{
		{"guest", "", 0, http.StatusUnauthorized},
		{"member", "log:read", common.RoleCommonUser, http.StatusForbidden},
		{"admin-profile", "profile:read", common.RoleAdminUser, http.StatusForbidden},
		{"admin-log", "log:read", common.RoleAdminUser, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/data/perf-metrics/summary", nil)
			if tc.role != 0 {
				user := model.User{Username: tc.name, AffCode: tc.name, Role: tc.role, Group: "default", Status: common.UserStatusEnabled}
				require.NoError(t, model.DB.Create(&user).Error)
				suffix, err := common.GenerateRandomCharsKey(43)
				require.NoError(t, err)
				raw := model.AccessTokenPrefix + suffix
				token := model.UserAccessToken{Name: tc.name, TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
				require.NoError(t, token.SetScopes([]string{tc.scope}))
				require.NoError(t, model.CreateUserAccessToken(user.Id, &token, service.AccessTokenMaxPerUser))
				req.Header.Set("Authorization", "Bearer "+raw)
			}
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)
			assert.Equal(t, tc.want, recorder.Code)
			assert.Contains(t, recorder.Header().Get("Cache-Control"), "no-store")
		})
	}
}

func TestSiteDocRoutesKeepDraftsPrivate(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SiteDocDirectory{}, &model.SiteDocArticle{}, &model.UserAccessToken{}, &model.AuditLog{}))
	require.NoError(t, model.DB.Create(&model.SiteDocDirectory{ID: 1, Revision: 1, Contents: `[{"id":"intro","title":"Intro","article_ids":[]}]`}).Error)
	draft, err := model.SaveSiteDocArticle(0, model.SiteDocArticleEdit{GroupID: "intro", Slug: "draft", Title: "Private title", Body: "Private body"})
	require.NoError(t, err)
	engine := gin.New()
	SetApiRouter(engine)
	for i, tc := range []struct {
		name, method, path, scope string
		role, want                int
	}{
		{"public catalog", "GET", "/api/docs", "", 0, http.StatusOK},
		{"private slug", "GET", "/api/docs/draft", "", 0, http.StatusNotFound},
		{"private directory", "GET", "/api/option/site-docs/directory", "", 0, http.StatusUnauthorized},
		{"admin role", "GET", "/api/option/site-docs/directory", "option:read", common.RoleAdminUser, http.StatusForbidden},
		{"read-only cannot publish", "PUT", "/api/option/site-docs/articles/" + strconv.Itoa(draft.ID), "option:read", common.RoleRootUser, http.StatusForbidden},
		{"root reads draft", "GET", "/api/option/site-docs/articles/" + strconv.Itoa(draft.ID), "option:read", common.RoleRootUser, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.role > 0 {
				suffix, err := common.GenerateRandomCharsKey(43)
				require.NoError(t, err)
				raw := model.AccessTokenPrefix + suffix
				user := model.User{Username: "docs" + strconv.Itoa(i), AffCode: "d" + strconv.Itoa(i), Role: tc.role, Group: "default", Status: common.UserStatusEnabled}
				require.NoError(t, model.DB.Create(&user).Error)
				token := model.UserAccessToken{Name: "docs", TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
				require.NoError(t, token.SetScopes([]string{tc.scope}))
				require.NoError(t, model.CreateUserAccessToken(user.Id, &token, service.AccessTokenMaxPerUser))
				req.Header.Set("Authorization", "Bearer "+raw)
			}
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)
			assert.Equal(t, tc.want, recorder.Code)
			if tc.name == "root reads draft" {
				assert.Contains(t, recorder.Body.String(), "Private body")
			} else {
				assert.NotContains(t, recorder.Body.String(), "Private title")
				assert.NotContains(t, recorder.Body.String(), "Private body")
			}
		})
	}
}

func TestAccessTokenCatalogCoversEveryPermission(t *testing.T) {
	catalog := service.AccessTokenCatalog(1, common.RoleRootUser)
	scopes := map[string]bool{}
	resources := map[string]int{}
	for _, group := range catalog {
		for _, resource := range group.Resources {
			resources[resource.Resource]++
			for _, action := range resource.Actions {
				scopes[resource.Resource+":"+action.Action] = true
			}
		}
	}
	for _, permission := range authz.AllPermissions() {
		assert.True(t, scopes[service.AccessTokenScopeOf(permission)], "root catalog lacks %s", service.AccessTokenScopeOf(permission))
	}
	for resource, count := range resources {
		assert.Equal(t, 1, count, "resource %s appears in more than one catalog entry", resource)
	}
}

func TestAccessTokenVerificationScopesAreAllListed(t *testing.T) {
	files, err := filepath.Glob("../service/*.go")
	require.NoError(t, err)
	fileSet := token.NewFileSet()
	var scopes []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fileSet, file, nil, 0)
		require.NoError(t, err)
		for _, declaration := range parsed.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST {
				continue
			}
			for _, spec := range general.Specs {
				value := spec.(*ast.ValueSpec)
				for i, name := range value.Names {
					if !strings.HasPrefix(name.Name, "VerificationScope") || i >= len(value.Values) {
						continue
					}
					literal, ok := value.Values[i].(*ast.BasicLit)
					require.True(t, ok, name.Name)
					scope, err := strconv.Unquote(literal.Value)
					require.NoError(t, err)
					scopes = append(scopes, scope)
				}
			}
		}
	}
	require.NotEmpty(t, scopes)
	for _, scope := range scopes {
		_, listed := service.AccessTokenVerificationScope(scope)
		assert.True(t, listed, "verification scope %s has no access token rule", scope)
	}
}
