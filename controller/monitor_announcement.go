package controller

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func UpdateMonitorAnnouncementDisplay(c *gin.Context) {
	id, ok := strings.CutPrefix(c.Param("id"), "monitor:")
	var edit struct {
		Content *string `json:"content"`
		Restore bool    `json:"restore"`
	}
	if !ok || id == "" || len(id) > 64 ||
		common.DecodeJsonBodyStrict(http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10), &edit) != nil ||
		(edit.Content != nil) == edit.Restore {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if edit.Content != nil {
		content := strings.TrimSpace(*edit.Content)
		if content == "" || strings.ContainsRune(content, 0) || utf8.RuneCountInString(content) > 50000 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Announcement text must contain 1 to 50,000 characters"))
			return
		}
		edit.Content = &content
	}
	if err := model.SetMonitorAnnouncementDisplay(c.Request.Context(), id, edit.Content); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Announcement not found"))
			return
		}
		common.SysError("Failed to update upstream monitor announcement")
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to save announcements"))
		return
	}
	recordManageAudit(c, "option.update", map[string]any{
		"key": monitorAnnouncementsOptionKey, "announcement_id": id, "restore_original": edit.Restore,
	})
	common.ApiSuccess(c, nil)
}
