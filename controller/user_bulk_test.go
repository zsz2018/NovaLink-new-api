package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type userBulkFixture struct {
	db       *gorm.DB
	router   *gin.Engine
	identity service.AuthIdentity
	access   string
}

func setupUserBulk(t *testing.T, role int) userBulkFixture {
	t.Helper()
	db := setupManageUserTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserBulkBatch{}, &model.UserBulkItem{}))
	require.NoError(t, db.AutoMigrate(&model.UserBulkBatch{}, &model.UserBulkItem{}))
	operator := createQuotaTestOperator(t, db, role)
	require.NoError(t, model.PublishUserAuthCache(operator.Id))
	bundle, err := service.CreateLoginSession(operator.Id, "password", "127.0.0.1", "user-bulk-test")
	require.NoError(t, err)
	identity, err := service.ParseAccessToken(bundle.AccessToken)
	require.NoError(t, err)
	router := gin.New()
	router.POST("/api/user/bulk", middleware.AdminAuth(), BulkManageUsers)
	return userBulkFixture{db: db, router: router, identity: identity, access: bundle.AccessToken}
}

func (f userBulkFixture) proof(t *testing.T, operation string) string {
	t.Helper()
	binding, err := service.BindVerificationOperation(service.VerificationOperation{Scope: service.VerificationScopeAdminUserBulk, Context: []byte(operation)})
	require.NoError(t, err)
	proof, _, err := service.IssueSecurityProof(f.identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	return proof
}

func (f userBulkFixture) request(body, proof string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/user/bulk", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+f.access)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Security-Proof", proof)
	f.router.ServeHTTP(recorder, request)
	return recorder
}

func decodeUserBulkItems(t *testing.T, recorder *httptest.ResponseRecorder) []model.UserBulkItem {
	t.Helper()
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			Results []model.UserBulkItem `json:"results"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, recorder.Body.String())
	return response.Data.Results
}

func TestUserBulkQuotaDeduplicatesRetriesAndAuditsPartialResults(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	users := []model.User{
		{Id: 1, Username: "bulk-credit", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100},
		{Id: 2, Username: "bulk-limit", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: common.MaxWalletQuota},
	}
	for i := range users {
		users[i].AffCode = users[i].Username
	}
	require.NoError(t, f.db.Create(&users).Error)
	proof := f.proof(t, `{"user_ids":[3,2,1],"action":"add_quota","quota":5}`)
	body := `{"batch_key":"quota-batch-key-001","user_ids":[2,1,3,1],"action":"add_quota","quota":5}`
	items := decodeUserBulkItems(t, f.request(body, proof))
	require.Len(t, items, 3)
	assert.True(t, items[0].Success)
	assert.Equal(t, 100, *items[0].BeforeQuota)
	assert.Equal(t, 105, *items[0].AfterQuota)
	assert.Equal(t, "quota_limit_exceeded", items[1].Code)
	assert.Equal(t, "target_not_found", items[2].Code)
	// The response can be recovered after a timeout without reusing a proof.
	assert.Equal(t, items, decodeUserBulkItems(t, f.request(body, "")))
	assert.Equal(t, items, decodeUserBulkItems(t, f.request(body, proof)))
	var user model.User
	require.NoError(t, f.db.First(&user, 1).Error)
	assert.Equal(t, 105, user.Quota)
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Find(&logs).Error)
	require.Len(t, logs, 1)
	var audits []model.AuditLog
	require.NoError(t, model.LOG_DB.Find(&audits).Error)
	require.Len(t, audits, 3)
	assert.True(t, audits[0].Success)
	params, err := common.Marshal(audits[0].Other.Op.Params)
	require.NoError(t, err)
	assert.Contains(t, string(params), `"from":100`)
	assert.Contains(t, string(params), `"to":105`)
	changed := strings.Replace(body, `"quota":5`, `"quota":6`, 1)
	assert.Equal(t, http.StatusConflict, f.request(changed, proof).Code)
	newKey := strings.Replace(body, "quota-batch-key-001", "quota-batch-key-002", 1)
	assert.Contains(t, f.request(newKey, proof).Body.String(), `"success":false`)
	require.NoError(t, f.db.First(&user, 1).Error)
	assert.Equal(t, 105, user.Quota)
}

func TestUserBulkProofBindsIDsActionAmountAndSession(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	users := []model.User{{Id: 1, Username: "bulk-one", Role: 1, Status: 1, Quota: 10}, {Id: 2, Username: "bulk-two", Role: 1, Status: 1, Quota: 10}}
	for i := range users {
		users[i].AffCode = users[i].Username
	}
	require.NoError(t, f.db.Create(&users).Error)
	proof := f.proof(t, `{"user_ids":[1],"action":"add_quota","quota":1}`)
	for _, operation := range []string{
		`"user_ids":[2],"action":"add_quota","quota":1`,
		`"user_ids":[1],"action":"disable"`,
		`"user_ids":[1],"action":"add_quota","quota":2`,
	} {
		response := f.request(`{"batch_key":"tampered-batch-key",`+operation+`}`, proof)
		assert.Contains(t, response.Body.String(), `"success":false`)
	}
	bundle, err := service.CreateLoginSession(f.identity.UserID, "password", "127.0.0.1", "other-session")
	require.NoError(t, err)
	originalAccess := f.access
	f.access = bundle.AccessToken
	body := `{"batch_key":"tampered-batch-key","user_ids":[1],"action":"add_quota","quota":1}`
	assert.Contains(t, f.request(body, proof).Body.String(), `"success":false`)
	f.access = originalAccess
	items := decodeUserBulkItems(t, f.request(body, proof))
	assert.True(t, items[0].Success, "tampering must not consume the valid proof")
	// Proof expiry is checked by the real handler before any ledger row exists.
	expired := f.proof(t, `{"user_ids":[2],"action":"disable"}`)
	require.NoError(t, f.db.Model(&model.AuthFlow{}).Where("user_id = ? AND consumed_at IS NULL", f.identity.UserID).Update("expires_at", "2000-01-01 00:00:00").Error)
	assert.Contains(t, f.request(`{"batch_key":"expired-batch-key","user_ids":[2],"action":"disable"}`, expired).Body.String(), `"success":false`)
	var target model.User
	require.NoError(t, f.db.First(&target, 2).Error)
	assert.Equal(t, 1, target.Status)
}

func TestUserBulkStatusPermissionsRevokeSessionsAndEnable(t *testing.T) {
	f := setupUserBulk(t, common.RoleAdminUser)
	users := []model.User{
		{Id: 1, Username: "bulk-common", Role: 1, Status: 1, AuthVersion: 1},
		{Id: 2, Username: "bulk-peer", Role: 10, Status: 1, AuthVersion: 1},
		{Id: 3, Username: "bulk-root", Role: 100, Status: 1, AuthVersion: 1},
	}
	for i := range users {
		users[i].AffCode = users[i].Username
	}
	require.NoError(t, f.db.Create(&users).Error)
	bundle, err := service.CreateLoginSession(1, "password", "127.0.0.1", "bulk-target")
	require.NoError(t, err)
	proof := f.proof(t, `{"user_ids":[1,2,3],"action":"disable"}`)
	items := decodeUserBulkItems(t, f.request(`{"batch_key":"disable-batch-key","user_ids":[1,2,3],"action":"disable"}`, proof))
	require.Len(t, items, 3)
	assert.True(t, items[0].Success)
	assert.Equal(t, "permission_denied", items[1].Code)
	assert.Equal(t, "permission_denied", items[2].Code)
	var user model.User
	require.NoError(t, f.db.First(&user, 1).Error)
	assert.Equal(t, 2, user.Status)
	assert.EqualValues(t, 2, user.AuthVersion)
	targetIdentity, err := service.ParseAccessToken(bundle.AccessToken)
	require.NoError(t, err)
	_, _, err = service.ValidateLoginSession(targetIdentity)
	assert.Error(t, err)
	var targetSession model.UserSession
	require.NoError(t, f.db.Where("sid = ?", targetIdentity.SessionID).First(&targetSession).Error)
	assert.Equal(t, model.UserSessionStatusRevoked, targetSession.Status)
	proof = f.proof(t, `{"user_ids":[1],"action":"enable"}`)
	body := `{"batch_key":"enable-batch-key-1","user_ids":[1],"action":"enable"}`
	assert.True(t, decodeUserBulkItems(t, f.request(body, proof))[0].Success)
	newSession, err := service.CreateLoginSession(1, "password", "127.0.0.1", "after-enable")
	require.NoError(t, err)
	decodeUserBulkItems(t, f.request(body, ""))
	newIdentity, err := service.ParseAccessToken(newSession.AccessToken)
	require.NoError(t, err)
	_, _, err = service.ValidateLoginSession(newIdentity)
	assert.NoError(t, err, "retrying enable must preserve sessions created after enable")
}

func TestUserBulkRejectsInvalidCountAmountAndRootTarget(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	for _, operation := range []string{
		`"user_ids":[],"action":"enable"`,
		`"user_ids":[0],"action":"enable"`,
		`"user_ids":[1],"action":"delete"`,
		`"user_ids":[1],"action":"add_quota","quota":0`,
		`"user_ids":[1],"action":"add_quota","quota":-1`,
		`"user_ids":[1],"action":"add_quota","quota":1.5`,
		fmt.Sprintf(`"user_ids":[1],"action":"add_quota","quota":%d`, common.MaxWalletQuota+1),
		`"user_ids":[1],"action":"disable","quota":1`,
		`"user_ids":[` + strings.Repeat("1,", 100) + `1],"action":"enable"`,
	} {
		assert.Equal(t, http.StatusBadRequest, f.request(`{"batch_key":"invalid-batch-key",`+operation+`}`, "").Code, operation)
	}
	proof := f.proof(t, `{"user_ids":[9999],"action":"disable"}`)
	items := decodeUserBulkItems(t, f.request(`{"batch_key":"root-disable-key-1","user_ids":[9999],"action":"disable"}`, proof))
	assert.Equal(t, "permission_denied", items[0].Code)
	var count int64
	require.NoError(t, f.db.Model(&model.UserBulkBatch{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

func TestUserBulkDatabaseFailureIsPerItemAndDoesNotPartiallyChangeUser(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	users := []model.User{
		{Id: 1, Username: "bulk-write-fail", Role: 1, Status: 1, AuthVersion: 1, AffCode: "write-fail"},
		{Id: 2, Username: "bulk-write-ok", Role: 1, Status: 1, AuthVersion: 1, AffCode: "write-ok"},
	}
	require.NoError(t, f.db.Create(&users).Error)
	failed := false
	require.NoError(t, f.db.Callback().Update().After("gorm:update").Register("test:bulk_fail_after_version", func(tx *gorm.DB) {
		if tx.Statement.Table == "users" && !failed {
			failed = true
			tx.AddError(fmt.Errorf("private user update failure"))
		}
	}))
	proof := f.proof(t, `{"user_ids":[1,2],"action":"disable"}`)
	items := decodeUserBulkItems(t, f.request(`{"batch_key":"partial-failure-key","user_ids":[1,2],"action":"disable"}`, proof))
	require.Len(t, items, 2)
	assert.Equal(t, "operation_failed", items[0].Code)
	assert.NotContains(t, items[0].Message, "private")
	assert.True(t, items[1].Success)
	require.NoError(t, f.db.First(&users[0], 1).Error)
	assert.Equal(t, 1, users[0].Status)
	assert.EqualValues(t, 1, users[0].AuthVersion)
	require.NoError(t, f.db.First(&users[1], 2).Error)
	assert.Equal(t, 2, users[1].Status)
	assert.EqualValues(t, 2, users[1].AuthVersion)
}

func TestUserBulkCreditProofScopesRequireRootAndStrictContext(t *testing.T) {
	for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
		t.Run(fmt.Sprintf("role_%d", role), func(t *testing.T) {
			f := setupUserBulk(t, role)
			f.router.GET("/api/verify/methods", middleware.AdminAuth(), GetVerificationMethods)
			for _, scope := range []string{service.VerificationScopeAdminUserCredit, service.VerificationScopeAdminUserCreditConfig} {
				recorder := httptest.NewRecorder()
				request := httptest.NewRequest(http.MethodGet, "/api/verify/methods?scope="+scope, nil)
				request.Header.Set("Authorization", "Bearer "+f.access)
				f.router.ServeHTTP(recorder, request)
				if role == common.RoleRootUser {
					assert.Equal(t, http.StatusOK, recorder.Code)
					assert.Contains(t, recorder.Body.String(), `"success":true`)
				} else {
					assert.Equal(t, http.StatusForbidden, recorder.Code)
				}
			}
		})
	}
	validHash := strings.Repeat("a", 64)
	for _, tc := range []struct{ scope, context string }{
		{service.VerificationScopeAdminUserCreditConfig, `{"version":null,"policy_hash":"` + validHash + `"}`},
		{service.VerificationScopeAdminUserCreditConfig, `{"version":-1,"policy_hash":"` + validHash + `"}`},
		{service.VerificationScopeAdminUserCreditConfig, `{"version":0,"policy_hash":"bad"}`},
		{service.VerificationScopeAdminUserCredit, `{"user_id":0,"change_hash":"` + validHash + `"}`},
		{service.VerificationScopeAdminUserCredit, `{"user_id":1,"change_hash":"` + strings.Repeat("z", 64) + `"}`},
		{service.VerificationScopeAdminUserCredit, `{"user_id":1,"change_hash":"` + validHash + `","extra":true}`},
	} {
		_, err := service.BindVerificationOperation(service.VerificationOperation{Scope: tc.scope, Context: []byte(tc.context)})
		assert.ErrorIs(t, err, service.ErrVerificationContextInvalid)
	}
}

func TestUserBulkConcurrentSameKeyOnlyCreditsOnce(t *testing.T) {
	f := setupUserBulk(t, common.RoleRootUser)
	require.NoError(t, f.db.Create(&model.User{Id: 1, Username: "concurrent-bulk", Role: 1, Status: 1, Quota: 10}).Error)
	proofs := []string{f.proof(t, `{"user_ids":[1],"action":"add_quota","quota":5}`), f.proof(t, `{"user_ids":[1],"action":"add_quota","quota":5}`)}
	var ready sync.WaitGroup
	ready.Add(2)
	release := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, proof := range proofs {
		go func() {
			ready.Done()
			<-release
			responses <- f.request(`{"batch_key":"concurrent-batch-1","user_ids":[1],"action":"add_quota","quota":5}`, proof)
		}()
	}
	ready.Wait()
	close(release)
	for range 2 {
		assert.True(t, decodeUserBulkItems(t, <-responses)[0].Success)
	}
	var target model.User
	require.NoError(t, f.db.First(&target, 1).Error)
	assert.Equal(t, 15, target.Quota)
	var count int64
	require.NoError(t, f.db.Model(&model.UserBulkItem{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}
