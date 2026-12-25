package handler

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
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
