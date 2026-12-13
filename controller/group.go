package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

func GetGroups(c *gin.Context) {
	groupNames := make([]string, 0)
	for groupName := range ratio_setting.GetGroupRatioCopy() {
		groupNames = append(groupNames, groupName)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    groupNames,
	})
}

func GetUserGroups(c *gin.Context) {
	usableGroups := make(map[string]map[string]any)
	userGroup := ""
	// /api/user/groups is public, so anonymous requests have no user id and use the public groups
	userId := c.GetInt("id")
	includeAvailability := userId > 0 && c.Query("include_model_availability") == "true"
	if userId > 0 {
		var err error
		userGroup, err = model.GetUserGroup(userId, false)
		if err != nil && includeAvailability {
			common.ApiError(c, err)
			return
		}
	}
	userUsableGroups := service.GetUserUsableGroups(userGroup)
	for groupName := range ratio_setting.GetGroupRatioCopy() {
		// UserUsableGroups contains the groups that the user can use
		if desc, ok := userUsableGroups[groupName]; ok {
			usableGroups[groupName] = map[string]any{
				"ratio": service.GetUserGroupRatio(userGroup, groupName),
				"desc":  desc,
			}
		}
	}
	if _, ok := userUsableGroups["auto"]; ok {
		usableGroups["auto"] = map[string]any{
			"ratio": "auto",
			"desc":  setting.GetUsableGroupDescription("auto"),
		}
	}
	if includeAvailability {
		// Availability is only a choice hint, not a change to group permissions.
		abilities, err := model.GetAllEnableAbilityWithChannels()
		if err != nil {
			common.ApiError(c, err)
			return
		}
		available := make(map[string]bool)
		for _, ability := range abilities {
			if ability.Group != "auto" && ability.Group != "" && ability.Model != "" {
				available[ability.Group] = true
			}
		}
		anyAvailable := false
		for group, info := range usableGroups {
			if group == "auto" {
				continue
			}
			info["has_available_models"] = available[group]
			anyAvailable = anyAvailable || available[group]
		}
		if auto, ok := usableGroups["auto"]; ok {
			// Custom Auto orders can use any selectable group, not just the inherited chain.
			auto["has_available_models"] = anyAvailable
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    usableGroups,
	})
}
