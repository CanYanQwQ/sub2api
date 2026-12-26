package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GetPromptInjection returns only the managed policy, never account credentials.
func (h *AccountHandler) GetPromptInjection(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	account, ok := h.promptInjectionAccount(c)
	if !ok {
		return
	}
	state, err := service.ParseAccountPromptInjectionState(account)
	if err != nil {
		response.InternalError(c, "Unable to read prompt injection configuration")
		return
	}
	response.Success(c, state)
}

// DisablePromptInjection immediately disables the saved policy without accepting
// an editor draft or replacing the stored prompt and model selection.
func (h *AccountHandler) DisablePromptInjection(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return
	}
	if c.Request.Body != nil {
		body, readErr := io.ReadAll(io.LimitReader(c.Request.Body, 1))
		if readErr != nil || len(body) != 0 {
			response.BadRequest(c, "Disable prompt injection does not accept a request body")
			return
		}
	}
	disabler, ok := h.adminService.(service.AccountPromptInjectionDisabler)
	if !ok {
		response.InternalError(c, "Unable to disable prompt injection")
		return
	}
	state, err := disabler.DisableAccountPromptInjection(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, service.ErrAccountNotFound) {
			response.NotFound(c, "Account not found")
		} else if errors.Is(err, service.ErrPromptInjectionAccessDenied) {
			response.ErrorFrom(c, err)
		} else {
			response.InternalError(c, "Unable to disable prompt injection")
		}
		return
	}
	response.Success(c, state)
}

// SavePromptInjection requires the policy revision last read by the editor.
// Older pages cannot overwrite an immediate disable or a newer policy save.
func (h *AccountHandler) SavePromptInjection(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var input struct {
		AccountIDs       []int64                               `json:"account_ids"`
		Config           *service.AccountPromptInjectionConfig `json:"config"`
		ExpectedRevision *int64                                `json:"expected_revision"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		response.BadRequest(c, "Invalid prompt injection configuration")
		return
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) || input.Config == nil || len(input.AccountIDs) != 1 || input.AccountIDs[0] <= 0 || input.ExpectedRevision == nil || *input.ExpectedRevision < 0 || *input.ExpectedRevision >= service.AccountPromptInjectionMaxRevision {
		response.BadRequest(c, "Select one account and provide its current expected_revision; refresh an older page before saving")
		return
	}
	updates := map[string]any{service.AccountPromptInjectionExtraKey: input.Config}
	if err := service.ValidateAccountPromptInjectionExtra(updates); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	writer, ok := h.adminService.(service.AccountPromptInjectionWriter)
	if !ok {
		response.InternalError(c, "Unable to save prompt injection configuration")
		return
	}
	id := input.AccountIDs[0]
	_, err := writer.SaveAccountPromptInjection(c.Request.Context(), id, *input.ExpectedRevision, *input.Config)
	if errors.Is(err, service.ErrPromptInjectionConflict) || errors.Is(err, service.ErrPromptInjectionAccessDenied) {
		response.ErrorFrom(c, err)
		return
	}
	result := service.BulkUpdateAccountsResult{
		SuccessIDs: []int64{}, FailedIDs: []int64{}, Results: []service.BulkUpdateAccountResult{},
	}
	item := service.BulkUpdateAccountResult{AccountID: id, Success: err == nil}
	if err == nil {
		result.Success, result.SuccessIDs = 1, []int64{id}
	} else {
		result.Failed, result.FailedIDs = 1, []int64{id}
		item.Error = "Unable to save prompt injection configuration"
		if errors.Is(err, service.ErrAccountNotFound) {
			item.Error = "Account not found"
		}
	}
	result.Results = append(result.Results, item)
	response.Success(c, result)
}

func (h *AccountHandler) promptInjectionAccount(c *gin.Context) (*service.Account, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return nil, false
	}
	account, err := h.adminService.GetAccount(c.Request.Context(), id)
	if err != nil || account == nil {
		response.NotFound(c, "Account not found")
		return nil, false
	}
	return account, true
}

type promptInjectionModel struct {
	ID      string   `json:"id"`
	Aliases []string `json:"aliases"`
}

// GetPromptInjectionModels discovers IDs without applying a new model mapping.
func (h *AccountHandler) GetPromptInjectionModels(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	account, ok := h.promptInjectionAccount(c)
	if !ok {
		return
	}
	models := make(map[string]map[string]bool)
	add := func(id, alias string) {
		id = strings.TrimSpace(id)
		if id == "" || strings.ContainsAny(id, "*?") {
			return
		}
		if models[id] == nil {
			models[id] = make(map[string]bool)
		}
		if alias != "" && alias != id {
			models[id][alias] = true
		}
	}
	for alias, target := range account.GetModelMapping() {
		if strings.ContainsAny(alias, "*?") {
			add(service.NormalizePromptInjectionUpstreamModelID(account, target), alias)
		} else {
			add(service.ResolveOpenAIAccountUpstreamModelForRequest(account, alias, false), alias)
		}
	}
	source := "configured"
	warnings := []string{}
	if h.accountTestService != nil {
		catalog, err := h.accountTestService.DiscoverPromptInjectionModels(c.Request.Context(), account)
		if err != nil {
			warnings = append(warnings, "Upstream model discovery is unavailable; configured models are shown. You can enter an exact upstream model ID manually.")
		} else if catalog != nil {
			if catalog.Skipped != "" {
				warnings = append(warnings, "The upstream model list was empty or incomplete; configured models are shown. You can enter an exact upstream model ID manually.")
			} else if catalog.DiscoverySource != "" {
				source = catalog.DiscoverySource
			}
			for _, id := range catalog.Models {
				add(service.NormalizePromptInjectionUpstreamModelID(account, id), id)
			}
			for _, warning := range catalog.Warnings {
				warnings = append(warnings, warning.Message)
			}
		}
	} else {
		warnings = append(warnings, "Upstream model discovery is unavailable; configured models are shown.")
	}
	entries := make([]promptInjectionModel, 0, len(models))
	for id, aliases := range models {
		entry := promptInjectionModel{ID: id, Aliases: []string{}}
		for alias := range aliases {
			entry.Aliases = append(entry.Aliases, alias)
		}
		sort.Strings(entry.Aliases)
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	response.Success(c, gin.H{"models": entries, "source": source, "warnings": warnings})
}
