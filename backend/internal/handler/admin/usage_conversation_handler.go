package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/usageconversation"
	"github.com/gin-gonic/gin"
)

func (h *UsageHandler) SetConversationManager(manager *usageconversation.Manager) {
	h.conversations = manager
}

func (h *UsageHandler) ConversationManager() *usageconversation.Manager {
	if h == nil {
		return nil
	}
	return h.conversations
}

// Conversation bodies require an interactive main-site administrator even
// when the surrounding admin router accepts observers or machine credentials.
func (h *UsageHandler) conversationAccess(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	role, ok := middleware.GetUserRoleFromContext(c)
	if !ok || role != service.RoleAdmin || c.GetString("auth_method") != service.AuditAuthMethodJWT {
		response.Forbidden(c, "Administrator login required")
		return false
	}
	if _, tenant := service.SubsiteTenantFromContext(c.Request.Context()); tenant {
		response.Forbidden(c, "Main-site administrator required")
		return false
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Forbidden(c, "Administrator login required")
		return false
	}
	if h.conversations == nil {
		response.Error(c, http.StatusServiceUnavailable, "Conversation storage unavailable")
		return false
	}
	allowed, err := h.conversations.IsMainAdmin(c.Request.Context(), subject.UserID)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "Conversation authorization unavailable")
		return false
	}
	if !allowed {
		response.Forbidden(c, "Main-site administrator required")
		return false
	}
	return true
}

func (h *UsageHandler) ConversationSettings(c *gin.Context) {
	if !h.conversationAccess(c) {
		return
	}
	settings, err := h.conversations.Settings(c.Request.Context())
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "Unable to read conversation settings")
		return
	}
	response.Success(c, settings)
}

func (h *UsageHandler) UpdateConversationSettings(c *gin.Context) {
	if !h.conversationAccess(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256)
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.Enabled == nil {
		response.BadRequest(c, "A boolean enabled field is required")
		return
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		response.BadRequest(c, "Invalid conversation settings")
		return
	}
	settings, err := h.conversations.UpdateSettings(c.Request.Context(), *input.Enabled)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "Unable to save conversation settings")
		return
	}
	middleware.SetAuditExtra(c, map[string]any{"enabled": settings.Enabled})
	response.Success(c, settings)
}

func conversationUsageID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid usage record ID")
		return 0, false
	}
	return id, true
}

func (h *UsageHandler) Conversation(c *gin.Context) {
	if !h.conversationAccess(c) {
		return
	}
	id, ok := conversationUsageID(c)
	if !ok {
		return
	}
	detail, err := h.conversations.GetForUsage(c.Request.Context(), id)
	if errors.Is(err, usageconversation.ErrUsageNotFound) {
		response.NotFound(c, "Usage record not found")
		return
	}
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "Unable to read conversation")
		return
	}
	middleware.SetAuditExtra(c, map[string]any{"result": detail.Available})
	response.Success(c, detail)
}

func (h *UsageHandler) DeleteConversation(c *gin.Context) {
	if !h.conversationAccess(c) {
		return
	}
	id, ok := conversationUsageID(c)
	if !ok {
		return
	}
	if err := h.conversations.DeleteForUsage(c.Request.Context(), id); err != nil {
		if errors.Is(err, usageconversation.ErrUsageNotFound) {
			response.NotFound(c, "Usage record not found")
		} else {
			response.Error(c, http.StatusServiceUnavailable, "Unable to delete conversation")
		}
		return
	}
	response.Success(c, gin.H{"deleted": true})
}
