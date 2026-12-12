package controller

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	supportTicketSubjectLimit   = 120
	supportTicketBodyLimit      = 4000
	supportTicketRequestLimit   = 64 * 1024
	supportTicketRequestIDLimit = 128
)

type SupportTicketController struct {
	Support bool
}

func (handler SupportTicketController) actor(c *gin.Context) (model.SupportTicketActor, bool) {
	identity, ok := requireBrowserSession(c)
	if !ok {
		return model.SupportTicketActor{}, false
	}
	if handler.Support && c.GetInt("role") < common.RoleAdminUser {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"))
		return model.SupportTicketActor{}, false
	}
	return model.SupportTicketActor{UserId: identity.UserID, Support: handler.Support}, true
}

func (handler SupportTicketController) Create(c *gin.Context) {
	actor, ok := handler.actor(c)
	if !ok {
		return
	}
	var request struct {
		Category  model.SupportTicketCategory `json:"category"`
		Subject   string                      `json:"subject"`
		RequestID string                      `json:"request_id"`
		Body      string                      `json:"body"`
	}
	const invalid = "Invalid support ticket data"
	if !decodeSupportTicketRequest(c, &request, invalid) {
		return
	}
	request.Subject = strings.TrimSpace(request.Subject)
	request.Body = strings.TrimSpace(request.Body)
	if !request.Category.Valid() || !validSupportTicketText(request.Body, supportTicketBodyLimit) ||
		(request.Subject != "" && !validSupportTicketText(request.Subject, supportTicketSubjectLimit)) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(invalid))
		return
	}
	ctx := c.Request.Context()
	if request.RequestID != "" {
		invalidRequest := common.NewMessage("Select a request from your usage logs")
		if request.Category != model.SupportTicketAPIError || !validSupportTicketText(request.RequestID, supportTicketRequestIDLimit) {
			common.ApiErrorStatus(c, http.StatusBadRequest, invalidRequest)
			return
		}
		owned, err := model.UserOwnsSupportTicketRequest(ctx, actor.UserId, request.RequestID)
		if err != nil {
			writeSupportTicketError(c, err)
			return
		}
		if !owned {
			common.ApiErrorStatus(c, http.StatusBadRequest, invalidRequest)
			return
		}
	}
	if request.Subject == "" {
		request.Subject = strings.Join(strings.Fields(request.Body), " ")
		if summary := []rune(request.Subject); len(summary) > supportTicketSubjectLimit {
			request.Subject = strings.TrimSpace(string(summary[:supportTicketSubjectLimit-1])) + "…"
		}
	}
	ticket, err := model.CreateSupportTicket(ctx, actor.UserId, request.Category, request.Subject, request.RequestID, request.Body)
	if err != nil {
		writeSupportTicketError(c, err)
		return
	}
	common.ApiSuccess(c, ticket)
}

func (handler SupportTicketController) ListRequests(c *gin.Context) {
	actor, ok := handler.actor(c)
	if !ok {
		return
	}
	const pageSize, maxPage = 20, 5000
	page, err := strconv.Atoi(c.DefaultQuery("p", "1"))
	if err != nil || page < 1 || page > maxPage {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid support ticket filter"))
		return
	}
	requestID := strings.TrimSpace(c.Query("request_id"))
	if requestID != "" && !validSupportTicketText(requestID, supportTicketRequestIDLimit) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid support ticket filter"))
		return
	}
	requests, err := model.ListSupportTicketRequests(c.Request.Context(), actor.UserId, page, pageSize, requestID)
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("support ticket request list failed: %T", err))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to query logs"))
		return
	}
	hasMore := len(requests) > pageSize && page < maxPage
	common.ApiSuccess(c, gin.H{"items": requests[:min(len(requests), pageSize)], "has_more": hasMore})
}

func (handler SupportTicketController) List(c *gin.Context) {
	actor, ok := handler.actor(c)
	if !ok {
		return
	}
	category := model.SupportTicketCategory(c.Query("category"))
	status := model.SupportTicketStatus(c.Query("status"))
	page := common.GetPageQuery(c)
	if (category != "" && !category.Valid()) || (status != "" && !status.Valid()) ||
		page.Page < 1 || page.PageSize < 1 || page.Page > math.MaxInt/page.PageSize {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid support ticket filter"))
		return
	}
	if err := model.ListSupportTickets(c.Request.Context(), actor, category, status, page); err != nil {
		writeSupportTicketError(c, err)
		return
	}
	common.ApiSuccess(c, page)
}

func (handler SupportTicketController) CountNeedingAttention(c *gin.Context) {
	actor, ok := handler.actor(c)
	if !ok {
		return
	}
	count, err := model.CountSupportTicketsNeedingAttention(c.Request.Context(), actor)
	if err != nil {
		writeSupportTicketError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"awaiting_reply": count})
}

func (handler SupportTicketController) ReadCompletion(c *gin.Context) {
	actor, ok := handler.actor(c)
	if !ok {
		return
	}
	id, ok := supportTicketID(c)
	if !ok {
		return
	}
	var request struct {
		Version *int64 `json:"version"`
	}
	const invalid = "Invalid support ticket data"
	if !decodeSupportTicketRequest(c, &request, invalid) {
		return
	}
	if request.Version == nil || *request.Version < 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(invalid))
		return
	}
	if err := model.ReadSupportTicketCompletion(c.Request.Context(), actor.UserId, id, *request.Version); err != nil {
		writeSupportTicketError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func (handler SupportTicketController) LinkedRequest(c *gin.Context) {
	actor, ok := handler.actor(c)
	if !ok {
		return
	}
	id, ok := supportTicketID(c)
	if !ok {
		return
	}
	request, err := model.GetLinkedSupportTicketRequest(c.Request.Context(), actor, id)
	if err != nil {
		writeSupportTicketError(c, err)
		return
	}
	common.ApiSuccess(c, request)
}

func (handler SupportTicketController) Detail(c *gin.Context) {
	actor, ok := handler.actor(c)
	if !ok {
		return
	}
	id, ok := supportTicketID(c)
	if !ok {
		return
	}
	var before, after int64
	beforeValue, hasBefore := c.GetQuery("before")
	afterValue, hasAfter := c.GetQuery("after")
	var cursorError error
	if hasBefore {
		before, cursorError = strconv.ParseInt(beforeValue, 10, 64)
	} else if hasAfter {
		after, cursorError = strconv.ParseInt(afterValue, 10, 64)
	}
	if cursorError != nil || (hasBefore && (before <= 0 || hasAfter)) || (hasAfter && after <= 0) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid support ticket filter"))
		return
	}
	detail, err := model.GetSupportTicketDetail(c.Request.Context(), actor, id, before, after)
	if err != nil {
		writeSupportTicketError(c, err)
		return
	}
	common.ApiSuccess(c, detail)
}

func (handler SupportTicketController) Reply(c *gin.Context) {
	actor, ok := handler.actor(c)
	if !ok {
		return
	}
	id, ok := supportTicketID(c)
	if !ok {
		return
	}
	var request struct {
		Body string `json:"body"`
	}
	const invalid = "Invalid support ticket message"
	if !decodeSupportTicketRequest(c, &request, invalid) {
		return
	}
	request.Body = strings.TrimSpace(request.Body)
	if !validSupportTicketText(request.Body, supportTicketBodyLimit) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(invalid))
		return
	}
	message, err := model.ReplyToSupportTicket(c.Request.Context(), actor, id, request.Body)
	if err != nil {
		writeSupportTicketError(c, err)
		return
	}
	common.ApiSuccess(c, message)
}

func (handler SupportTicketController) SetStatus(c *gin.Context) {
	actor, ok := handler.actor(c)
	if !ok {
		return
	}
	id, ok := supportTicketID(c)
	if !ok {
		return
	}
	var request struct {
		Action string `json:"action"`
	}
	const invalid = "Invalid support ticket status action"
	if !decodeSupportTicketRequest(c, &request, invalid) {
		return
	}
	switch request.Action {
	case "close", "reopen":
	case "start", "complete":
		if !actor.Support {
			common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"))
			return
		}
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(invalid))
		return
	}
	ticket, err := model.ChangeSupportTicketStatus(c.Request.Context(), actor, id, request.Action)
	if err != nil {
		writeSupportTicketError(c, err)
		return
	}
	common.ApiSuccess(c, ticket)
}

func supportTicketID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		writeSupportTicketError(c, gorm.ErrRecordNotFound)
		return 0, false
	}
	return id, true
}

func decodeSupportTicketRequest(c *gin.Context, request any, invalid string) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, supportTicketRequestLimit)
	if err := common.DecodeJsonBodyStrict(c.Request.Body, request); err != nil {
		var overflow *http.MaxBytesError
		if errors.As(err, &overflow) {
			common.ApiErrorStatus(c, http.StatusRequestEntityTooLarge, common.NewMessage("Support ticket request is too large"))
		} else {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(invalid))
		}
		return false
	}
	return true
}

func validSupportTicketText(text string, limit int) bool {
	return text != "" && utf8.RuneCountInString(text) <= limit && !strings.ContainsRune(text, '\x00')
}

func writeSupportTicketError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Support ticket not found"))
	case errors.Is(err, model.ErrSupportTicketClosed):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("This support ticket is closed"))
	case errors.Is(err, model.ErrSupportTicketCompleted):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("This support ticket is completed"))
	case errors.Is(err, model.ErrSupportTicketTransition):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("This support ticket status cannot be changed"))
	default:
		logger.LogError(c.Request.Context(), common.LogText("support ticket operation failed (%s %s): %T", c.Request.Method, c.FullPath(), err))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Unable to process the support ticket"))
	}
}
