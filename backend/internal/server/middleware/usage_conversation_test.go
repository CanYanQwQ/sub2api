package middleware

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/usageconversation"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUsageConversationMiddlewareKeepsOriginalQuestionAndDeliveredText(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	manager, err := usageconversation.NewManager(db, strings.Repeat("12", 32))
	require.NoError(t, err)
	defer manager.Stop()
	mock.ExpectQuery(`SELECT value FROM settings WHERE key=\$1`).
		WithArgs(usageconversation.SettingKey).
		WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow("true"))
	before := activeConversationCaptures.Load()
	router := gin.New()
	router.Use(ClientRequestID())
	router.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyAPIKey), &service.APIKey{ID: 7, UserID: 9})
		c.Next()
	})
	router.Use(UsageConversation(manager))
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		original, readErr := httputil.ReadRequestBodyWithPrealloc(c.Request)
		require.NoError(t, readErr)
		require.Contains(t, string(original), "actual question")
		c.Request.Body = httputil.NewPrereadBody([]byte(`{"messages":[{"role":"user","content":"rewritten provider input"}]}`))
		_, readErr = httputil.ReadRequestBodyWithPrealloc(c.Request)
		require.NoError(t, readErr)
		c.Header("Content-Type", "text/event-stream")
		_, _ = c.Writer.WriteString("data: {\"id\":\"response\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"delivered answer\"}}]}\n\n")
		c.Writer.Flush()
		_, _ = c.Writer.WriteString("data: [DONE]\n\n")
		usageconversation.BindUsage(c.Request.Context(), c.Writer.Header().Get(service.ProviderUsageIDHeader), 7, 9, false)
	})
	body := `{"messages":[{"role":"system","content":"private system"},{"role":"developer","content":"private developer"},{"role":"user","content":"actual question"}]}`
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), "delivered answer")
	require.Equal(t, before, activeConversationCaptures.Load(), "finished captures must return their memory admission slot")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUsageConversationMiddlewareDisabledDoesNotReadBodies(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	manager, err := usageconversation.NewManager(db, strings.Repeat("12", 32))
	require.NoError(t, err)
	defer manager.Stop()
	mock.ExpectQuery(`SELECT value FROM settings WHERE key=\$1`).
		WithArgs(usageconversation.SettingKey).
		WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow("false"))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyAPIKey), &service.APIKey{ID: 7, UserID: 9})
		c.Next()
	})
	router.Use(UsageConversation(manager))
	router.POST("/v1/responses", func(c *gin.Context) {
		require.Nil(t, usageconversation.FromContext(c.Request.Context()))
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader("unparsed"))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	require.Equal(t, http.StatusNoContent, response.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUsageConversationWriterPreservesTransportFailure(t *testing.T) {
	var records []usageconversation.Record
	capture := usageconversation.NewCapture("/v1/responses", usageconversation.Record{
		RequestID: "client:fixture", APIKeyID: 7, UserID: 9, CreatedAt: time.Now(),
	}, func(record usageconversation.Record) bool { records = append(records, record); return true })
	ctx := usageconversation.WithCapture(context.Background(), capture)
	usageconversation.ObserveRequest(ctx, []byte(`{"input":"question"}`))
	writer := &conversationResponseWriter{ResponseWriter: &failedConversationWriter{}, capture: capture}
	_, err := writer.WriteString(`{"id":"r","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`)
	require.Error(t, err)
	usageconversation.BindUsage(ctx, "client:fixture", 7, 9, false)
	capture.Finish(200)
	require.Len(t, records, 1)
	require.False(t, records[0].Entry.Complete)
}

type failedConversationWriter struct{ gin.ResponseWriter }

func (*failedConversationWriter) Header() http.Header { return make(http.Header) }
func (*failedConversationWriter) Write(body []byte) (int, error) {
	return len(body), context.Canceled
}
