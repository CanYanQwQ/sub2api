package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type gatewayPromptInjectionContextKey struct{}

type gatewayPromptInjectionReceipt struct {
	accountID          int64
	model              string
	beforeInstructions string
	beforeInput        string
	inputChanged       bool
	after              [32]byte
}

type gatewayPromptInjectionScope struct {
	mu       sync.Mutex
	receipts []gatewayPromptInjectionReceipt
}

// WithGatewayPromptInjection opts an authenticated customer chat request into
// account prompt rules. Background callers of the same forwarding services do
// not acquire this scope.
func WithGatewayPromptInjection(ctx context.Context) context.Context {
	return context.WithValue(ctx, gatewayPromptInjectionContextKey{}, &gatewayPromptInjectionScope{})
}

// GatewayPromptInjectionRequest scopes only Chat/Responses ingress. Compact,
// media, token counting, and native provider endpoints remain outside it.
func GatewayPromptInjectionRequest() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := strings.TrimRight(c.Request.URL.Path, "/")
		responses := strings.HasSuffix(path, "/responses")
		chat := strings.HasSuffix(path, "/chat/completions")
		if (c.Request.Method == "POST" && (responses || chat)) || (c.Request.Method == "GET" && responses) {
			c.Request = c.Request.WithContext(WithGatewayPromptInjection(c.Request.Context()))
		}
		c.Next()
	}
}

// Responses-to-Chat conversion can turn mid-history system/developer items into
// user messages. Remove our old fragments while their original roles are still
// available; the final send hook applies the current account policy afterward.
func cleanGatewayResponsesPromptBeforeChat(ctx context.Context, body []byte) ([]byte, error) {
	if scope, _ := ctx.Value(gatewayPromptInjectionContextKey{}).(*gatewayPromptInjectionScope); scope == nil {
		return body, nil
	}
	return InjectAccountSystemPrompt(nil, "responses", "", body)
}

func (s *OpenAIGatewayService) injectGatewayAccountPrompt(ctx context.Context, c *gin.Context, account *Account, protocol, model string, body []byte) ([]byte, error) {
	scope, _ := ctx.Value(gatewayPromptInjectionContextKey{}).(*gatewayPromptInjectionScope)
	if scope == nil {
		return body, nil
	}
	if s != nil && s.accountRepo != nil && account != nil {
		readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		latest, err := s.accountRepo.GetByID(readCtx, account.ID)
		cancel()
		if err != nil {
			return nil, fmt.Errorf("read current account prompt policy: %w", err)
		}
		if latest == nil || latest.ID != account.ID {
			return nil, fmt.Errorf("current account prompt policy is unavailable")
		}
		copy := *account
		copy.Extra = maps.Clone(account.Extra)
		if copy.Extra == nil {
			copy.Extra = make(map[string]any)
		}
		delete(copy.Extra, AccountPromptInjectionExtraKey)
		if policy, exists := latest.Extra[AccountPromptInjectionExtraKey]; exists {
			copy.Extra[AccountPromptInjectionExtraKey] = policy
		}
		account = &copy
	}
	out, err := s.injectAccountSystemPromptTracked(ctx, account, protocol, model, body)
	if err != nil {
		return nil, err
	}
	if err := s.checkAPIKeyLongContextBeforeSend(ctx, c, out, model); err != nil {
		return nil, err
	}
	if protocol == "responses" && account != nil && !bytes.Equal(body, out) {
		if digest, ok := gatewayPromptInjectionDigest(out); ok {
			receipt := gatewayPromptInjectionReceipt{accountID: account.ID, model: model, beforeInstructions: gjson.GetBytes(body, "instructions").Raw, after: digest}
			if beforeInput, afterInput := gjson.GetBytes(body, "input").Raw, gjson.GetBytes(out, "input").Raw; beforeInput != afterInput && openAIAgentRecoveryInputDigest(body) != openAIAgentRecoveryInputDigest(out) {
				receipt.beforeInput, receipt.inputChanged = beforeInput, true
			}
			scope.mu.Lock()
			if len(scope.receipts) == 4 {
				scope.receipts = scope.receipts[1:]
			}
			scope.receipts = append(scope.receipts, receipt)
			scope.mu.Unlock()
		}
	}
	return out, nil
}

// injectAccountSystemPromptTracked dispatches the saved account policy: the
// normal prepend/append track, or the standalone po-jia track whose layers are
// read live from the site-wide master template.
func (s *OpenAIGatewayService) injectAccountSystemPromptTracked(ctx context.Context, account *Account, protocol, model string, body []byte) ([]byte, error) {
	cfg, err := ParseAccountPromptInjectionConfig(account)
	if err != nil {
		return nil, err
	}
	if cfg.Mode != AccountPojiaMode || selectAccountPromptRule(cfg, model) == nil {
		return InjectAccountSystemPrompt(account, protocol, model, body)
	}
	if s == nil || s.settingService == nil {
		return nil, fmt.Errorf("po-jia template service is unavailable")
	}
	template, err := s.settingService.GetPromptPojiaTemplate(ctx)
	if err != nil {
		return nil, err
	}
	return InjectAccountPojiaSystemPrompt(account, protocol, model, body, template)
}

// HTTP builders finish their provider adaptations before this hook, so the
// receipt covers the exact body checked by replay guards and sent upstream.
func (s *OpenAIGatewayService) injectGatewayAccountPromptRequest(c *gin.Context, account *Account, req *http.Request) (*http.Request, error) {
	if scope, _ := req.Context().Value(gatewayPromptInjectionContextKey{}).(*gatewayPromptInjectionScope); scope == nil {
		return req, nil
	}
	if req.GetBody == nil {
		return nil, fmt.Errorf("account prompt injection requires a replayable upstream body")
	}
	reader, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		return nil, err
	}
	out, err := s.injectGatewayAccountPrompt(req.Context(), c, account, "responses", gjson.GetBytes(body, "model").String(), body)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(body, out) {
		return req, nil
	}
	next := req.Clone(withOAuth429WireBody(req.Context(), out))
	next.Body = io.NopCloser(bytes.NewReader(out))
	next.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(out)), nil }
	next.ContentLength = int64(len(out))
	if next.Header.Get("Content-Length") != "" {
		next.Header.Set("Content-Length", strconv.Itoa(len(out)))
	}
	return next, nil
}

func gatewayPromptInjectionDigest(body []byte) ([32]byte, bool) {
	if !openAIEncryptedJSONUnambiguous(body) {
		return [32]byte{}, false
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return [32]byte{}, false
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return [32]byte{}, false
	}
	return sha256.Sum256(canonical), true
}

// gatewayPromptInjectionValidationBody reverses only an exact server-produced
// instructions transformation for existing replay proofs. Wire bytes are never
// changed here. Every other field remains subject to the original guards.
func gatewayPromptInjectionValidationBody(ctx context.Context, account *Account, body []byte) ([]byte, error) {
	scope, _ := ctx.Value(gatewayPromptInjectionContextKey{}).(*gatewayPromptInjectionScope)
	if scope == nil || account == nil {
		return body, nil
	}
	scope.mu.Lock()
	defer scope.mu.Unlock()
	model := gjson.GetBytes(body, "model").String()
	for attempt := 0; attempt < len(scope.receipts); attempt++ {
		digest, ok := gatewayPromptInjectionDigest(body)
		if !ok {
			return body, nil
		}
		matched := false
		for i := len(scope.receipts) - 1; i >= 0; i-- {
			receipt := scope.receipts[i]
			if receipt.accountID != account.ID || receipt.model != model || receipt.after != digest {
				continue
			}
			var err error
			if receipt.beforeInstructions == "" {
				body, err = sjson.DeleteBytes(body, "instructions")
			} else {
				body, err = sjson.SetRawBytes(body, "instructions", []byte(receipt.beforeInstructions))
			}
			if err != nil {
				return nil, err
			}
			if receipt.inputChanged {
				if receipt.beforeInput == "" {
					body, err = sjson.DeleteBytes(body, "input")
				} else {
					body, err = sjson.SetRawBytes(body, "input", []byte(receipt.beforeInput))
				}
				if err != nil {
					return nil, err
				}
			}
			matched = true
			break
		}
		if !matched {
			break
		}
	}
	return body, nil
}

func (s *OpenAIGatewayService) injectGatewayAccountWSPrompt(ctx context.Context, c *gin.Context, account *Account, model string, body []byte) ([]byte, error) {
	if gjson.GetBytes(body, "type").String() != "response.create" {
		return body, nil
	}
	if response := gjson.GetBytes(body, "response"); response.IsObject() {
		next, err := s.injectGatewayAccountPrompt(ctx, c, account, "responses", model, []byte(response.Raw))
		if err != nil || string(next) == response.Raw {
			return body, err
		}
		return sjson.SetRawBytes(body, "response", next)
	}
	return s.injectGatewayAccountPrompt(ctx, c, account, "responses", model, body)
}
