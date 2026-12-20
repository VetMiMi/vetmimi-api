package chat

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/VetMiMi/vetmimi-api/internal/booking"
	"github.com/VetMiMi/vetmimi-api/internal/db"
	"github.com/VetMiMi/vetmimi-api/internal/web"
)

type replyBody struct {
	Locale    string        `json:"locale" binding:"required,oneof=en my"`
	Messages  []messageBody `json:"messages" binding:"required,min=1,max=20,dive"`
	Knowledge string        `json:"knowledge" binding:"max=40000"`
}

type messageBody struct {
	Role string `json:"role" binding:"required,oneof=user assistant"`
	Text string `json:"text" binding:"required,max=1000"`
}

type statusResponse struct {
	Enabled bool `json:"enabled"`
}

// replyResponse's cards are one of the four card responses, told apart by type.
type replyResponse struct {
	Reply       string   `json:"reply"`
	Crisis      bool     `json:"crisis"`
	Suggestions []string `json:"suggestions"`
	Cards       []any    `json:"cards"`
}

type servicesCardResponse struct {
	Type     string                  `json:"type"`
	Services []booking.PublicService `json:"services"`
}

type timesCardResponse struct {
	Type     string              `json:"type"`
	Service  serviceNameResponse `json:"service"`
	Timezone string              `json:"timezone"`
	Days     []dayResponse       `json:"days"`
}

type serviceNameResponse struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type dayResponse struct {
	Date  string         `json:"date"`
	Slots []slotResponse `json:"slots"`
}

type slotResponse struct {
	StartsAt time.Time `json:"startsAt"`
	EndsAt   time.Time `json:"endsAt"`
}

type articleCardResponse struct {
	Type  string `json:"type"`
	Slug  string `json:"slug"`
	Title string `json:"title"`
}

type pageCardResponse struct {
	Type string `json:"type"`
	Page string `json:"page"`
}

// status lets the site hide the chat while it is off.
func (h *Handler) status(c *gin.Context) {
	c.JSON(http.StatusOK, statusResponse{Enabled: h.Client.Enabled()})
}

// reply stores nothing, and its log never holds what the visitor or the model wrote.
func (h *Handler) reply(c *gin.Context) {
	var body replyBody
	if !web.BindJSON(c, &body) {
		return
	}
	ctx := c.Request.Context()

	conversation := Conversation{
		Locale:    body.Locale,
		Messages:  make([]Message, len(body.Messages)),
		Knowledge: body.Knowledge,
	}
	for i, message := range body.Messages {
		conversation.Messages[i] = Message(message)
	}
	reply, err := Answer(ctx, db.New(h.Pool), h.Client, conversation, h.Now())
	if err != nil {
		web.Error(c, err)
		return
	}

	kinds := make([]string, len(reply.Cards))
	for i, card := range reply.Cards {
		kinds[i] = card.Kind
	}
	slog.InfoContext(ctx, "chat_answered", "request_id", web.RequestID(ctx), "locale", body.Locale,
		"crisis", reply.Crisis, "cards", kinds)
	c.JSON(http.StatusOK, newReplyResponse(reply))
}

func newReplyResponse(reply Reply) replyResponse {
	response := replyResponse{
		Reply:       reply.Text,
		Crisis:      reply.Crisis,
		Suggestions: reply.Suggestions,
		Cards:       make([]any, len(reply.Cards)),
	}
	for i, card := range reply.Cards {
		response.Cards[i] = newCardResponse(card)
	}
	return response
}

func newCardResponse(card Card) any {
	switch card.Kind {
	case kindServices:
		return servicesCardResponse{Type: card.Kind, Services: card.Services}
	case kindTimes:
		response := timesCardResponse{
			Type:     card.Kind,
			Service:  serviceNameResponse{Slug: card.Service.Slug, Name: card.Service.Name},
			Timezone: card.Timezone,
			Days:     make([]dayResponse, len(card.Days)),
		}
		for i, day := range card.Days {
			response.Days[i] = dayResponse{
				Date:  day.Date.Format(time.DateOnly),
				Slots: make([]slotResponse, len(day.Slots)),
			}
			for j, slot := range day.Slots {
				response.Days[i].Slots[j] = slotResponse{StartsAt: slot.Start.UTC(), EndsAt: slot.End.UTC()}
			}
		}
		return response
	case kindArticle:
		return articleCardResponse{Type: card.Kind, Slug: card.Article.Slug, Title: card.Article.Title}
	}
	return pageCardResponse{Type: card.Kind, Page: card.Page}
}
