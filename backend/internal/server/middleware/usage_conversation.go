package middleware

import (
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/usageconversation"
	"github.com/gin-gonic/gin"
)

// Capture memory has its own process-wide admission budget. Exhaustion skips
// recording; model forwarding and financial records keep their existing path.
var activeConversationCaptures atomic.Int64

const maxActiveConversationCaptures = 64

func UsageConversation(manager *usageconversation.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		if manager == nil || c.Request == nil ||
			!usageconversation.SupportedPath(c.Request.URL.Path) ||
			(c.Request.Method != http.MethodPost && c.Request.Method != http.MethodGet) {
			c.Next()
			return
		}
		key, ok := GetAPIKeyFromContext(c)
		if !ok || key == nil || !manager.Enabled(c.Request.Context()) {
			c.Next()
			return
		}
		if activeConversationCaptures.Add(1) > maxActiveConversationCaptures {
			activeConversationCaptures.Add(-1)
			c.Next()
			return
		}
		requestID, _ := c.Request.Context().Value(ctxkey.ClientRequestID).(string)
		capture := usageconversation.NewCapture(c.Request.URL.Path, usageconversation.Record{
			RequestID: service.ClientUsageRequestID(requestID),
			UserID:    key.UserID, APIKeyID: key.ID, CreatedAt: time.Now().UTC(),
		}, manager.Enqueue)
		capture.SetRelease(func() { activeConversationCaptures.Add(-1) })
		c.Request = c.Request.WithContext(usageconversation.WithCapture(c.Request.Context(), capture))
		writer := &conversationResponseWriter{ResponseWriter: c.Writer, capture: capture}
		c.Writer = writer
		defer func() { capture.Finish(c.Writer.Status()) }()
		c.Next()
	}
}

type conversationResponseWriter struct {
	gin.ResponseWriter
	capture *usageconversation.Capture
}

func (w *conversationResponseWriter) Write(body []byte) (int, error) {
	n, err := w.ResponseWriter.Write(body)
	if n > 0 && !strings.EqualFold(w.Header().Get("Upgrade"), "websocket") {
		w.capture.WriteResponse(body[:n], w.Header().Get("Content-Type"))
	}
	if err != nil || n != len(body) {
		w.capture.MarkWriteFailure()
	}
	return n, err
}

func (w *conversationResponseWriter) WriteString(body string) (int, error) {
	return w.Write([]byte(body))
}

func (w *conversationResponseWriter) Flush() { _ = w.FlushError() }

func (w *conversationResponseWriter) FlushError() error {
	err := service.FlushGatewayResponse(w.ResponseWriter)
	if err != nil {
		w.capture.MarkWriteFailure()
	}
	return err
}

func (w *conversationResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
