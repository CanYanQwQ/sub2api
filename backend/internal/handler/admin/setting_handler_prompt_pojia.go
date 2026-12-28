package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// poemiaTemplateView is the admin-facing shape of the master template; the
// extra flag lets the UI label the bundled default corpus.
type poemiaTemplateView struct {
	System    string `json:"system"`
	Tail      string `json:"tail"`
	Anchor    string `json:"anchor"`
	IsDefault bool   `json:"isDefault"`
}

// GetPromptPojiaTemplate returns the site-wide po-jia master corpus (three
// layers) without account credentials or per-account state.
func (h *SettingHandler) GetPromptPojiaTemplate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	template, isDefault, err := h.settingService.GetPromptPojiaTemplateWithSource(c.Request.Context())
	if err != nil {
		response.InternalError(c, "Unable to read po-jia template")
		return
	}
	response.Success(c, poemiaTemplateView{
		System: template.System, Tail: template.Tail, Anchor: template.Anchor, IsDefault: isDefault,
	})
}

// UpdatePromptPojiaTemplate replaces the master corpus. Every account in
// po-jia mode follows the saved template from its next request.
func (h *SettingHandler) UpdatePromptPojiaTemplate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 3<<20)
	var input service.AccountPojiaTemplate
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		response.BadRequest(c, "Invalid po-jia template payload")
		return
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		response.BadRequest(c, "Invalid po-jia template payload")
		return
	}
	saved, err := h.settingService.SavePromptPojiaTemplate(c.Request.Context(), input)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, saved)
}
