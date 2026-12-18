package chat

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VetMiMi/vetmimi-api/internal/assistant"
	"github.com/VetMiMi/vetmimi-api/internal/clock"
	"github.com/VetMiMi/vetmimi-api/internal/web"
)

type Handler struct {
	Pool   *pgxpool.Pool
	Client *assistant.Client
	Now    clock.Now
}

var (
	visitorLimit = web.Rule{
		Name:   "chat",
		Limit:  30,
		Window: time.Hour,
		By:     web.ByVisitorIP,
	}
	// dailyLimit counts every visitor together, so a flood cannot run up the Gemini bill.
	dailyLimit = web.Rule{
		Name:       "chat-daily",
		Limit:      300,
		Window:     24 * time.Hour,
		By:         func(*gin.Context) string { return "everyone" },
		FailClosed: true,
	}
)

func (h *Handler) Routes(r web.Routes) {
	r.Public.GET("/public/chat", h.status)
	r.PublicLarge.POST("/public/chat", r.Limit(visitorLimit), r.Limit(dailyLimit), h.reply)
}
