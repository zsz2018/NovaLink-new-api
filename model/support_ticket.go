package model

import (
	"context"
	"errors"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type SupportTicketCategory string

func (category SupportTicketCategory) Valid() bool {
	switch category {
	case "api_error", "general", "technical_support", "account", "payment", "feature_request", "issue_report", "report", "other":
		return true
	default:
		return false
	}
}

type SupportTicketStatus string

const (
	SupportTicketPending    SupportTicketStatus = "pending"
	SupportTicketInProgress SupportTicketStatus = "in_progress"
	SupportTicketCompleted  SupportTicketStatus = "completed"
	SupportTicketClosed     SupportTicketStatus = "closed"
)

func (status SupportTicketStatus) Valid() bool {
	return status == SupportTicketPending || status == SupportTicketInProgress || status == SupportTicketCompleted || status == SupportTicketClosed
}

const SupportTicketAPIError SupportTicketCategory = "api_error"

var (
	ErrSupportTicketClosed     = errors.New("support ticket is closed")
	ErrSupportTicketCompleted  = errors.New("support ticket is completed")
	ErrSupportTicketTransition = errors.New("support ticket status transition is invalid")
)

func migrateSupportTicketStatuses(db *gorm.DB) error {
	return db.Model(&SupportTicket{}).
		Where("status IN ?", []string{"waiting_support", "waiting_user"}).
		UpdateColumn("status", gorm.Expr("CASE WHEN status = ? THEN ? ELSE ? END", "waiting_support", SupportTicketPending, SupportTicketInProgress)).Error
}

type SupportTicketRequest struct {
	RequestId string `json:"request_id"`
	ModelName string `json:"model_name"`
	CreatedAt int64  `json:"created_at"`
	Type      int    `json:"type"`
}

// The picker and submission check use the same set of the owner's gateway logs.
func supportTicketRequestLogs(ctx context.Context, userId int) *gorm.DB {
	return LOG_DB.WithContext(ctx).Model(&Log{}).Where("logs.user_id = ? AND logs.type IN ? AND logs.request_id <> ?", userId, []int{LogTypeConsume, LogTypeError}, "")
}

func supportTicketRequestDetails(ctx context.Context, userId int) *gorm.DB {
	order := "logs.id DESC"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	return supportTicketRequestLogs(ctx, userId).
		Select("logs.request_id, logs.model_name, logs.created_at, logs.type").Order(order)
}

func ListSupportTicketRequests(ctx context.Context, userId, page, pageSize int, requestId string) ([]SupportTicketRequest, error) {
	requests := make([]SupportTicketRequest, 0)
	if requestId != "" {
		if page != 1 {
			return requests, nil
		}
		request, err := findSupportTicketRequest(ctx, userId, requestId)
		if request != nil {
			requests = append(requests, *request)
		}
		return requests, err
	}
	err := supportTicketRequestDetails(ctx, userId).
		Offset((page - 1) * pageSize).Limit(pageSize + 1).Find(&requests).Error
	return requests, err
}

func findSupportTicketRequest(ctx context.Context, userId int, requestId string) (*SupportTicketRequest, error) {
	var candidates []SupportTicketRequest
	if err := supportTicketRequestDetails(ctx, userId).Where("logs.request_id = ?", requestId).Find(&candidates).Error; err != nil {
		return nil, err
	}
	// MySQL collations can match IDs that differ in case. Require the exact ID shown in the picker.
	for _, candidate := range candidates {
		if candidate.RequestId == requestId {
			return &candidate, nil
		}
	}
	return nil, nil
}

func UserOwnsSupportTicketRequest(ctx context.Context, userId int, requestId string) (bool, error) {
	request, err := findSupportTicketRequest(ctx, userId, requestId)
	return request != nil, err
}

func GetLinkedSupportTicketRequest(ctx context.Context, actor SupportTicketActor, id int) (*SupportTicketRequest, error) {
	var ticket SupportTicket
	if err := actor.tickets(supportTicketDB(ctx)).Select("user_id", "request_id").Where("id = ?", id).Take(&ticket).Error; err != nil {
		return nil, err
	}
	if ticket.RequestId == "" {
		return nil, nil
	}
	return findSupportTicketRequest(ctx, ticket.UserId, ticket.RequestId)
}

type SupportTicket struct {
	Id                     int                   `json:"id" gorm:"primaryKey;index:idx_support_tickets_activity,priority:2;index:idx_support_tickets_owner_activity,priority:3;index:idx_support_tickets_status_activity,priority:3"`
	UserId                 int                   `json:"user_id" gorm:"not null;index:idx_support_tickets_owner_activity,priority:1"`
	Category               SupportTicketCategory `json:"category" gorm:"size:24;not null"`
	Subject                string                `json:"subject" gorm:"size:120;not null"`
	RequestId              string                `json:"request_id" gorm:"size:128;not null"`
	Status                 SupportTicketStatus   `json:"status" gorm:"size:24;not null;index:idx_support_tickets_status_activity,priority:1"`
	LastSequence           int64                 `json:"-" gorm:"not null"`
	SupportHandledSequence int64                 `json:"-" gorm:"not null;default:0"`
	// Previously completed tickets have version zero and no recorded read.
	CompletionVersion     int64 `json:"-" gorm:"not null;default:0"`
	ReadCompletionVersion int64 `json:"-" gorm:"not null;default:-1"`
	CreatedAt             int64 `json:"created_at" gorm:"not null"`
	UpdatedAt             int64 `json:"updated_at" gorm:"not null;index:idx_support_tickets_activity,priority:1;index:idx_support_tickets_owner_activity,priority:2;index:idx_support_tickets_status_activity,priority:2"`
}

type SupportTicketMessage struct {
	TicketId   int    `json:"-" gorm:"primaryKey;autoIncrement:false"`
	Sequence   int64  `json:"sequence" gorm:"column:message_number;primaryKey;autoIncrement:false"`
	SenderId   int    `json:"-" gorm:"not null"`
	SenderRole string `json:"sender_role" gorm:"size:8;not null"`
	SenderName string `json:"sender_name,omitempty" gorm:"-"`
	Body       string `json:"body" gorm:"type:text;not null"`
	CreatedAt  int64  `json:"created_at" gorm:"not null"`
}

type SupportTicketDetail struct {
	Ticket                  SupportTicket          `json:"ticket"`
	Messages                []SupportTicketMessage `json:"messages"`
	HasMore                 bool                   `json:"has_more"`
	UnreadCompletionVersion *int64                 `json:"unread_completion_version,omitempty"`
}

// SupportTicketActor scopes every user query to the authenticated owner.
// Support is granted only through the separate administrator routes.
type SupportTicketActor struct {
	UserId  int
	Support bool
}

// Ticket text may contain private diagnostics. Never include it in SQL logs,
// including when the gateway is running in debug mode.
func supportTicketDB(ctx context.Context) *gorm.DB {
	return DB.WithContext(ctx).Session(&gorm.Session{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
}

func (actor SupportTicketActor) tickets(db *gorm.DB) *gorm.DB {
	query := db.Model(&SupportTicket{})
	if !actor.Support {
		query = query.Where("user_id = ?", actor.UserId)
	}
	return query
}

func CreateSupportTicket(ctx context.Context, userId int, category SupportTicketCategory, subject, requestId, body string) (SupportTicket, error) {
	now := common.GetTimestamp()
	ticket := SupportTicket{
		UserId: userId, Category: category, Subject: subject, RequestId: requestId,
		Status: SupportTicketPending, LastSequence: 1, CreatedAt: now, UpdatedAt: now,
	}
	err := supportTicketDB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&ticket).Error; err != nil {
			return err
		}
		return tx.Create(&SupportTicketMessage{
			TicketId: ticket.Id, Sequence: 1, SenderId: userId, SenderRole: "user", Body: body, CreatedAt: now,
		}).Error
	})
	return ticket, err
}

func ListSupportTickets(ctx context.Context, actor SupportTicketActor, category SupportTicketCategory, status SupportTicketStatus, page *common.PageInfo) error {
	query := actor.tickets(supportTicketDB(ctx))
	if category != "" {
		query = query.Where("category = ?", category)
	}
	if status != "" {
		query = query.Where("status = ?", status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return err
	}
	items := make([]SupportTicket, 0)
	if err := query.Order("updated_at DESC, id DESC").Offset(page.GetStartIdx()).Limit(page.GetPageSize()).Find(&items).Error; err != nil {
		return err
	}
	page.SetTotal(int(total))
	page.SetItems(items)
	return nil
}

func CountSupportTicketsNeedingAttention(ctx context.Context, actor SupportTicketActor) (int64, error) {
	db := supportTicketDB(ctx)
	query := actor.tickets(db)
	active := []SupportTicketStatus{SupportTicketPending, SupportTicketInProgress}
	senderRole := "support"
	if actor.Support {
		senderRole = "user"
	}
	latestFromOtherSide := db.Model(&SupportTicketMessage{}).Select("1").
		Where("support_ticket_messages.ticket_id = support_tickets.id").
		Where("support_ticket_messages.message_number = support_tickets.last_sequence AND support_ticket_messages.sender_role = ?", senderRole)
	if actor.Support {
		query = query.Where("status IN ? AND last_sequence > support_handled_sequence AND EXISTS (?)", active, latestFromOtherSide)
	} else {
		query = query.Where("((status IN ? AND EXISTS (?)) OR (status = ? AND completion_version > read_completion_version))",
			active, latestFromOtherSide, SupportTicketCompleted)
	}
	var count int64
	err := query.Count(&count).Error
	return count, err
}

func ReadSupportTicketCompletion(ctx context.Context, ownerID, id int, version int64) error {
	owner := SupportTicketActor{UserId: ownerID}
	db := supportTicketDB(ctx)
	updated := owner.tickets(db).Where("id = ? AND status = ? AND completion_version = ? AND read_completion_version < ?",
		id, SupportTicketCompleted, version, version).UpdateColumn("read_completion_version", version)
	if updated.Error != nil || updated.RowsAffected > 0 {
		return updated.Error
	}
	// An already-read or superseded completion is a no-op for the owner.
	var ticket SupportTicket
	return owner.tickets(db).Select("id").Where("id = ?", id).Take(&ticket).Error
}

func GetSupportTicketDetail(ctx context.Context, actor SupportTicketActor, id int, before, after int64) (SupportTicketDetail, error) {
	const pageSize = 50
	detail := SupportTicketDetail{Messages: make([]SupportTicketMessage, 0)}
	db := supportTicketDB(ctx)
	if err := actor.tickets(db).Where("id = ?", id).Take(&detail.Ticket).Error; err != nil {
		return detail, err
	}
	query := db.Where("ticket_id = ? AND message_number <= ?", id, detail.Ticket.LastSequence)
	if after > 0 {
		query = query.Where("message_number > ?", after).Order("message_number ASC")
	} else {
		if before > 0 {
			query = query.Where("message_number < ?", before)
		}
		query = query.Order("message_number DESC")
	}
	if err := query.Limit(pageSize + 1).Find(&detail.Messages).Error; err != nil {
		return detail, err
	}
	detail.HasMore = len(detail.Messages) > pageSize
	if detail.HasMore {
		detail.Messages = detail.Messages[:pageSize]
	}
	if after == 0 {
		slices.Reverse(detail.Messages)
	}
	ticket := &detail.Ticket
	if !actor.Support && before == 0 && !(after > 0 && detail.HasMore) &&
		ticket.Status == SupportTicketCompleted && ticket.CompletionVersion > ticket.ReadCompletionVersion {
		detail.UnreadCompletionVersion = &ticket.CompletionVersion
	}
	return detail, fillSupportTicketSenderNames(db, detail.Messages)
}

func fillSupportTicketSenderNames(db *gorm.DB, messages []SupportTicketMessage) error {
	if len(messages) == 0 {
		return nil
	}
	ids := make([]int, 0, len(messages))
	for _, message := range messages {
		ids = append(ids, message.SenderId)
	}
	var users []struct {
		Id          int
		DisplayName string
		Username    string
	}
	if err := db.Model(&User{}).Select("id", "display_name", "username").Where("id IN ?", ids).Find(&users).Error; err != nil {
		return err
	}
	names := make(map[int]string, len(users))
	for _, user := range users {
		name := user.DisplayName
		if name == "" {
			name = user.Username
		}
		names[user.Id] = name
	}
	for i := range messages {
		messages[i].SenderName = names[messages[i].SenderId]
	}
	return nil
}

func ReplyToSupportTicket(ctx context.Context, actor SupportTicketActor, id int, body string) (SupportTicketMessage, error) {
	role := "user"
	if actor.Support {
		role = "support"
	}
	message := SupportTicketMessage{TicketId: id, SenderId: actor.UserId, SenderRole: role, Body: body}
	err := supportTicketDB(ctx).Transaction(func(tx *gorm.DB) error {
		// A write first serializes sequence allocation and status changes for this
		// ticket on all engines, including SQLite. The increment rolls back with
		// the insert, so polling can safely advance through committed sequences.
		changes := map[string]any{"last_sequence": gorm.Expr("last_sequence + 1")}
		if actor.Support {
			changes["status"] = SupportTicketInProgress
		}
		updated := actor.tickets(tx).Where("id = ? AND status IN ?", id, []SupportTicketStatus{SupportTicketPending, SupportTicketInProgress}).Updates(changes)
		if updated.Error != nil {
			return updated.Error
		}
		var ticket SupportTicket
		if err := actor.tickets(tx).Where("id = ?", id).Take(&ticket).Error; err != nil {
			return err
		}
		if updated.RowsAffected == 0 {
			if ticket.Status == SupportTicketCompleted {
				return ErrSupportTicketCompleted
			}
			return ErrSupportTicketClosed
		}
		message.Sequence, message.CreatedAt = ticket.LastSequence, ticket.UpdatedAt
		messages := []SupportTicketMessage{message}
		if err := fillSupportTicketSenderNames(tx, messages); err != nil {
			return err
		}
		message = messages[0]
		return tx.Create(&message).Error
	})
	return message, err
}

func ChangeSupportTicketStatus(ctx context.Context, actor SupportTicketActor, id int, action string) (SupportTicket, error) {
	var ticket SupportTicket
	active := []SupportTicketStatus{SupportTicketPending, SupportTicketInProgress}
	var next SupportTicketStatus
	var from []SupportTicketStatus
	switch action {
	case "start":
		next, from = SupportTicketInProgress, []SupportTicketStatus{SupportTicketPending}
	case "complete":
		next, from = SupportTicketCompleted, active
	case "close":
		next, from = SupportTicketClosed, active
	case "reopen":
		next, from = SupportTicketPending, []SupportTicketStatus{SupportTicketCompleted, SupportTicketClosed}
	default:
		return ticket, ErrSupportTicketTransition
	}
	if (action == "start" || action == "complete") && !actor.Support {
		return ticket, ErrSupportTicketTransition
	}
	changes := map[string]any{"status": next}
	if actor.Support && action != "reopen" {
		changes["support_handled_sequence"] = gorm.Expr("last_sequence")
	}
	if action == "complete" {
		changes["completion_version"] = gorm.Expr("completion_version + 1")
	}
	err := supportTicketDB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := actor.tickets(tx).Where("id = ? AND status IN ?", id, from).Updates(changes).Error; err != nil {
			return err
		}
		if err := actor.tickets(tx).Where("id = ?", id).Take(&ticket).Error; err != nil {
			return err
		}
		if ticket.Status != next {
			return ErrSupportTicketTransition
		}
		return nil
	})
	return ticket, err
}
