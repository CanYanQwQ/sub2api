package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *PaymentHandler) RechargeLeaderboard(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 6*time.Second)
	defer cancel()
	if h == nil || h.configService == nil || !h.configService.RechargeLeaderboardEnabled(ctx) {
		response.NotFound(c, "Not found")
		return
	}
	if h.paymentService == nil {
		response.InternalError(c, "Unable to load recharge leaderboard")
		return
	}
	result, err := h.paymentService.GetRechargeLeaderboard(ctx)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func (h *PaymentHandler) RechargeLeaderboardAvatar(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 6*time.Second)
	defer cancel()
	if h == nil || h.configService == nil || !h.configService.RechargeLeaderboardEnabled(ctx) || h.paymentService == nil {
		response.NotFound(c, "Not found")
		return
	}
	data, contentType, err := h.paymentService.GetRechargeLeaderboardAvatar(ctx, c.Param("token"))
	if errors.Is(err, service.ErrRechargeLeaderboardAvatarNotFound) {
		response.NotFound(c, "Not found")
		return
	}
	if err != nil {
		response.InternalError(c, "Unable to load leaderboard avatar")
		return
	}
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Data(http.StatusOK, contentType, data)
}
