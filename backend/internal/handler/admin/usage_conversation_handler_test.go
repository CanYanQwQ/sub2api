package admin

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/usageconversation"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func conversationTestHandler(t *testing.T) (*UsageHandler, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	manager, err := usageconversation.NewManager(db, strings.Repeat("24", 32))
	require.NoError(t, err)
	return &UsageHandler{conversations: manager}, mock
}

func conversationTestRouter(h *UsageHandler, role, method string, tenant bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
		c.Set(string(middleware.ContextKeyUserRole), role)
		c.Set("auth_method", method)
		if tenant {
			c.Request = c.Request.WithContext(service.WithSubsiteTenant(context.Background(), &service.Subsite{ID: 1}))
		}
	})
	router.GET("/usage/:id/conversation", h.Conversation)
	router.DELETE("/usage/:id/conversation", h.DeleteConversation)
	router.GET("/usage/conversation-settings", h.ConversationSettings)
	router.PUT("/usage/conversation-settings", h.UpdateConversationSettings)
	return router
}

func TestUsageConversationRejectsNonInteractiveOrNonAdminPrincipals(t *testing.T) {
	for _, principal := range []struct {
		name, role, method string
		tenant             bool
	}{
		{"user", service.RoleUser, "jwt", false},
		{"observer", service.RoleObserver, "jwt", false},
		{"admin_key", service.RoleAdmin, "admin_api_key", false},
		{"mcp", service.RoleAdmin, "mcp_oauth", false},
		{"missing_method", service.RoleAdmin, "", false},
		{"subsite_host", service.RoleAdmin, "jwt", true},
	} {
		t.Run(principal.name, func(t *testing.T) {
			h, mock := conversationTestHandler(t)
			router := conversationTestRouter(h, principal.role, principal.method, principal.tenant)
			for _, path := range []string{"/usage/1/conversation", "/usage/conversation-settings"} {
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
				require.Equal(t, http.StatusForbidden, w.Code)
				require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			}
			require.NoError(t, mock.ExpectationsWereMet(), "rejected principals must not reach storage")
		})
	}
}

func TestUsageConversationChecksMainSiteAdminInDatabase(t *testing.T) {
	h, mock := conversationTestHandler(t)
	mock.ExpectQuery(`SELECT EXISTS \([\s\S]*FROM users WHERE id=\$1 AND role='admin' AND status='active'[\s\S]*subsite_id IS NULL`).
		WithArgs(int64(9)).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	w := httptest.NewRecorder()
	conversationTestRouter(h, service.RoleAdmin, "jwt", false).
		ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/usage/1/conversation", nil))
	require.Equal(t, http.StatusForbidden, w.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUsageConversationSettingsStrictlyValidatePayload(t *testing.T) {
	for _, payload := range []string{`{}`, `{"enabled":null}`, `{"enabled":"true"}`, `{"enabled":true,"question":"secret"}`, `{"enabled":true} {}`, strings.Repeat(" ", 257)} {
		t.Run(payload[:min(len(payload), 25)], func(t *testing.T) {
			h, mock := conversationTestHandler(t)
			mock.ExpectQuery(`SELECT EXISTS`).WithArgs(int64(9)).
				WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, "/usage/conversation-settings", bytes.NewBufferString(payload))
			req.Header.Set("Content-Type", "application/json")
			conversationTestRouter(h, service.RoleAdmin, "jwt", false).ServeHTTP(w, req)
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.NoError(t, mock.ExpectationsWereMet(), "invalid payload must not change the switch")
		})
	}
}

func TestUsageConversationRejectsInvalidRecordID(t *testing.T) {
	for _, id := range []string{"0", "-1", "1 OR 1=1", "9223372036854775808"} {
		h, mock := conversationTestHandler(t)
		mock.ExpectQuery(`SELECT EXISTS`).WithArgs(int64(9)).
			WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
		w := httptest.NewRecorder()
		path := "/usage/" + strings.ReplaceAll(id, " ", "%20") + "/conversation"
		conversationTestRouter(h, service.RoleAdmin, "jwt", false).
			ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.NoError(t, mock.ExpectationsWereMet())
	}
}
