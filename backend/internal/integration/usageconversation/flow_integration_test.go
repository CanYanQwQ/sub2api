//go:build integration

package usageconversation_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/usageconversation"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// The only database source is this explicit, disposable test URL. Neither
// config.yaml nor the application's production environment is consulted.
func conversationFlowDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("SUB2API_CONVERSATION_TEST_DSN")
	if dsn == "" {
		t.Skip("SUB2API_CONVERSATION_TEST_DSN must identify an isolated test database")
	}
	connection, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"postgres", "postgresql"}, connection.Scheme)
	require.NotEmpty(t, connection.Host)
	root, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	schema := "conversation_flow_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = root.ExecContext(ctx, "CREATE SCHEMA "+pq.QuoteIdentifier(schema))
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := root.ExecContext(ctx, "DROP SCHEMA "+pq.QuoteIdentifier(schema)+" CASCADE")
		require.NoError(t, err)
	})
	query := connection.Query()
	query.Set("search_path", schema)
	connection.RawQuery = query.Encode()
	db, err := sql.Open("postgres", connection.String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.ExecContext(ctx, `
		CREATE TABLE settings (key TEXT PRIMARY KEY,value TEXT NOT NULL,updated_at TIMESTAMPTZ DEFAULT NOW());
		CREATE TABLE users (id BIGINT PRIMARY KEY,role TEXT,status TEXT,subsite_id BIGINT,deleted_at TIMESTAMPTZ);
		CREATE TABLE usage_logs (
			id BIGSERIAL PRIMARY KEY,request_id TEXT NOT NULL,api_key_id BIGINT NOT NULL,user_id BIGINT NOT NULL,
			input_tokens BIGINT NOT NULL,output_tokens BIGINT NOT NULL,actual_cost NUMERIC(20,8) NOT NULL
		);
		INSERT INTO users(id,role,status) VALUES(9,'admin','active'),(10,'user','active');`)
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("450_usage_conversations.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	return db
}

func conversationAdminRouter(manager *usageconversation.Manager) *gin.Engine {
	h := admin.NewUsageHandler(nil, nil, nil, nil)
	h.SetConversationManager(manager)
	router := gin.New()
	// Authentication itself is covered separately. Here a controlled test
	// identity exercises the handler's additional database authorization.
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		c.Set("auth_method", service.AuditAuthMethodJWT)
	})
	router.GET("/api/v1/admin/usage/:id/conversation", h.Conversation)
	router.DELETE("/api/v1/admin/usage/:id/conversation", h.DeleteConversation)
	return router
}

func conversationDetail(t *testing.T, router *gin.Engine, id int64) usageconversation.Detail {
	t.Helper()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/admin/usage/%d/conversation", id), nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	var envelope struct {
		Code int                      `json:"code"`
		Data usageconversation.Detail `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
	require.Zero(t, envelope.Code)
	return envelope.Data
}

func TestUsageConversationHTTPToAdminFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := conversationFlowDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	manager, err := usageconversation.NewManager(db, strings.Repeat("91", 32))
	require.NoError(t, err)
	manager.Start()
	t.Cleanup(manager.Stop)
	_, err = manager.UpdateSettings(ctx, true)
	require.NoError(t, err)
	adminRouter := conversationAdminRouter(manager)
	tests := []struct {
		name, path, route, body, contentType, response, question, answer string
	}{
		{
			name: "Chat JSON", path: "/v1/chat/completions", route: "/v1/chat/completions",
			body: `{"messages":[{"role":"system","content":"secret-system"},{"role":"developer","content":"secret-developer"},` +
				`{"role":"user","content":"old question"},{"role":"assistant","content":"old answer"},` +
				`{"role":"tool","content":"secret-tool"},{"role":"user","content":"latest chat question"}]}`,
			contentType: "application/json",
			response: `{"id":"chat-fixture","choices":[{"index":0,"message":{"role":"assistant",` +
				`"content":"# Chat answer\n\n- visible","reasoning_content":"secret-reasoning","tool_calls":[{"arguments":"secret-tool"}]},` +
				`"finish_reason":"stop"}]}`,
			question: "latest chat question", answer: "# Chat answer\n\n- visible",
		},
		{
			name: "Responses SSE", path: "/v1/responses", route: "/v1/responses",
			body: `{"instructions":"secret-system","input":[{"role":"developer","content":"secret-developer"},` +
				`{"role":"user","content":"old question"},{"type":"function_call_output","output":"secret-tool"},` +
				`{"role":"user","content":[{"type":"input_text","text":"latest responses question"}]}]}`,
			contentType: "text/event-stream",
			response: "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp-fixture\"}}\n\n" +
				"data: {\"type\":\"response.reasoning_text.delta\",\"delta\":\"secret-reasoning\"}\n\n" +
				"data: {\"type\":\"response.function_call_arguments.delta\",\"delta\":\"secret-tool\"}\n\n" +
				"data: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"type\":\"message\",\"role\":\"assistant\",\"phase\":\"commentary\",\"content\":[]}}\n\n" +
				"data: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"delta\":\"secret-progress\"}\n\n" +
				"data: {\"type\":\"response.output_item.added\",\"output_index\":1,\"item\":{\"type\":\"message\",\"role\":\"assistant\",\"phase\":\"final_answer\",\"content\":[]}}\n\n" +
				"data: {\"type\":\"response.output_text.delta\",\"output_index\":1,\"content_index\":0,\"delta\":\"**Responses answer**\"}\n\n" +
				"data: {\"type\":\"response.output_item.done\",\"output_index\":1,\"item\":{\"type\":\"message\",\"role\":\"assistant\",\"content\":[]}}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-fixture\",\"status\":\"completed\"}}\n\n",
			question: "latest responses question", answer: "**Responses answer**",
		},
		{
			name: "Claude SSE", path: "/v1/messages", route: "/v1/messages",
			body: `{"system":"secret-system","messages":[{"role":"user","content":"latest claude question"},` +
				`{"role":"assistant","content":[{"type":"tool_use","input":{"text":"secret-tool"}}]},` +
				`{"role":"user","content":[{"type":"tool_result","content":"secret-tool"}]}]}`,
			contentType: "text/event-stream",
			response: "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg-fixture\",\"role\":\"assistant\"}}\n\n" +
				"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\"}}\n\n" +
				"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"secret-reasoning\"}}\n\n" +
				"data: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\"}}\n\n" +
				"data: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"secret-tool\"}}\n\n" +
				"data: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
				"data: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"text_delta\",\"text\":\"Claude visible answer\"}}\n\n" +
				"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n" +
				"data: {\"type\":\"message_stop\"}\n\n",
			question: "latest claude question", answer: "Claude visible answer",
		},
		{
			name: "Gemini JSON", path: "/v1beta/models/test:generateContent", route: "/v1beta/models/*modelAction",
			body: `{"systemInstruction":{"parts":[{"text":"secret-system"}]},"contents":[{"role":"model","parts":[{"text":"old answer"}]},` +
				`{"role":"user","parts":[{"text":"latest gemini question"},{"functionResponse":{"response":{"text":"secret-tool"}}}]}]}`,
			contentType: "application/json",
			response: `{"responseId":"gemini-fixture","candidates":[{"index":0,"content":{"role":"model","parts":[` +
				`{"thought":true,"text":"secret-reasoning"},{"text":"Gemini visible answer"}]},` +
				`"finishReason":"STOP"}]}`,
			question: "latest gemini question", answer: "Gemini visible answer",
		},
		{
			name: "Responses clarification reply", path: "/v1/responses", route: "/v1/responses",
			body:        `{"input":"<send_user_message_question_reply>\n[{\"questionItemId\":\"[\\\"request_user_input_async\\\",\\\"call_synthetic\\\",0]\",\"question\":\"secret-template\",\"answer\":\"human clarification\"}]\n</send_user_message_question_reply>"}`,
			contentType: "application/json",
			response:    `{"id":"clarification-fixture","status":"completed","output":[{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"clarification answer"}]}]}`,
			question:    "human clarification", answer: "clarification answer",
		},
		{
			name: "Responses uncertain background", path: "/v1/responses", route: "/v1/responses",
			body:        `{"input":"**Output language / 输出语言: 中文 (zh)**\nsecret-template\n**保真 / Fidelity**\nsynthetic background task"}`,
			contentType: "application/json",
			response:    `{"id":"background-fixture","status":"completed","output":[{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"secret-background-output"}]}]}`,
			question:    "", answer: "",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			router := gin.New()
			var usageID int64
			router.Use(middleware.ClientRequestID())
			router.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 7, UserID: 10, User: &service.User{ID: 10}})
			})
			router.Use(middleware.UsageConversation(manager))
			router.POST(test.route, func(c *gin.Context) {
				body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
				require.NoError(t, err)
				require.Equal(t, test.body, string(body))
				// The original read is authoritative; a later helper read of
				// rewritten upstream instructions must not replace the question.
				c.Request.Body = pkghttputil.NewPrereadBody([]byte(`{"input":"rewritten-secret"}`))
				_, err = pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
				require.NoError(t, err)
				c.Header("Content-Type", test.contentType)
				for offset := 0; offset < len(test.response); offset += 7 {
					_, err = c.Writer.Write([]byte(test.response[offset:min(offset+7, len(test.response))]))
					require.NoError(t, err)
				}
				requestID, _ := c.Request.Context().Value(ctxkey.ClientRequestID).(string)
				require.NotEmpty(t, requestID)
				requestID = service.ClientUsageRequestID(requestID)
				// Insert only fixture usage metadata, then invoke the exact
				// binding used by the normal billing services.
				err = db.QueryRowContext(ctx, `INSERT INTO usage_logs
					(request_id,api_key_id,user_id,input_tokens,output_tokens,actual_cost)
					VALUES($1,7,10,43,17,0.03) RETURNING id`, requestID).Scan(&usageID)
				require.NoError(t, err)
				usageconversation.BindUsage(c.Request.Context(), requestID, 7, 10, false)
			})
			w := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, test.path, bytes.NewBufferString(test.body))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(w, request)
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, test.response, w.Body.String(), "recording must not alter downstream bytes")
			require.Positive(t, usageID)
			require.Eventually(t, func() bool {
				detail, err := manager.GetForUsage(ctx, usageID)
				return err == nil && detail.Available
			}, 5*time.Second, 10*time.Millisecond)
			detail := conversationDetail(t, adminRouter, usageID)
			require.True(t, detail.Available)
			require.True(t, detail.Complete)
			require.False(t, detail.Truncated)
			require.Equal(t, test.question, detail.Question)
			require.Equal(t, test.answer, detail.Answer)
			require.NotNil(t, detail.ExpiresAt)
			serialized, err := json.Marshal(detail)
			require.NoError(t, err)
			for _, hidden := range []string{"secret-system", "secret-developer", "secret-tool", "secret-reasoning", "secret-progress", "secret-template", "secret-background-output", "rewritten-secret", "old answer", "old question"} {
				require.NotContains(t, string(serialized), hidden)
			}
			deleteRecorder := httptest.NewRecorder()
			adminRouter.ServeHTTP(deleteRecorder, httptest.NewRequest(http.MethodDelete,
				"/api/v1/admin/usage/"+strconv.FormatInt(usageID, 10)+"/conversation", nil))
			require.Equal(t, http.StatusOK, deleteRecorder.Code, deleteRecorder.Body.String())
			deleted := conversationDetail(t, adminRouter, usageID)
			require.False(t, deleted.Available)
			require.Equal(t, "deleted", deleted.Reason)
			require.Empty(t, deleted.Question)
			require.Empty(t, deleted.Answer)
			var input, output int
			var cost string
			require.NoError(t, db.QueryRowContext(ctx, `SELECT input_tokens,output_tokens,actual_cost::text
				FROM usage_logs WHERE id=$1`, usageID).Scan(&input, &output, &cost))
			require.Equal(t, 43, input)
			require.Equal(t, 17, output)
			require.Equal(t, "0.03000000", cost)
		})
	}
}
