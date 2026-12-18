// Package chat answers visitors on the website through Gemini. The model
// writes a short reply and picks what to show; Answer fills each pick with
// real services, times, articles and pages. Nothing is stored.
package chat

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/VetMiMi/vetmimi-api/internal/apperr"
	"github.com/VetMiMi/vetmimi-api/internal/assistant"
	"github.com/VetMiMi/vetmimi-api/internal/booking"
	"github.com/VetMiMi/vetmimi-api/internal/content"
	"github.com/VetMiMi/vetmimi-api/internal/db"
)

// Conversation is one request: the messages so far, ending with the
// visitor's, and Knowledge, the site's own text about the practice.
type Conversation struct {
	Locale    string
	Messages  []Message
	Knowledge string
}

// Message's Role is user or assistant.
type Message struct {
	Role string
	Text string
}

type Reply struct {
	Text        string
	Crisis      bool
	Suggestions []string
	Cards       []Card
}

// Card is real data to show under a reply; Kind says which fields are set.
type Card struct {
	Kind     string
	Services []booking.PublicService
	Service  booking.PublicService
	Timezone string
	Days     []booking.SlotDay
	Article  content.Article
	Page     string
}

// picked is the model's answer: its words, and what it wants shown.
type picked struct {
	Reply       string   `json:"reply"`
	Crisis      bool     `json:"crisis"`
	Suggestions []string `json:"suggestions"`
	Show        []shown  `json:"show"`
}

type shown struct {
	Kind    string `json:"kind"`
	Service string `json:"service"`
	Article string `json:"article"`
	Page    string `json:"page"`
}

const (
	kindServices = "services"
	kindTimes    = "times"
	kindArticle  = "article"
	kindPage     = "page"
)

const (
	maxCards       = 3
	maxSuggestions = 3
	maxArticles    = 100
	// A times card looks timesDays ahead and keeps the first maxDays days and maxSlots times of each.
	timesDays = 14
	maxDays   = 3
	maxSlots  = 4
	// Gemini's thinking counts against the limit, so it is generous for a short reply.
	maxTokens = 8192
)

var (
	errOff = apperr.New(apperr.FeatureUnavailable,
		"The website chat is off: GEMINI_API_KEY is empty on the server.")
	errFailed = apperr.New(apperr.AIFailed, "The chat assistant gave no usable answer; try again.")
)

// Answer asks Gemini once. A crisis reply carries no cards and no suggestions,
// and a card the model asked for that matches no real data is dropped.
func Answer(ctx context.Context, q db.Querier, client *assistant.Client, conversation Conversation,
	now time.Time) (Reply, error) {
	if !client.Enabled() {
		return Reply{}, errOff
	}
	last := len(conversation.Messages) - 1
	if last < 0 || conversation.Messages[last].Role != "user" {
		field := apperr.FieldError{Field: "/messages/" + strconv.Itoa(max(last, 0)) + "/role", Message: "must be user"}
		return Reply{}, apperr.Invalid("The last message must be the visitor's.", field)
	}
	services, err := booking.ListPublicServices(ctx, q, conversation.Locale)
	if err != nil {
		return Reply{}, err
	}
	articles, err := content.ListArticles(ctx, q, conversation.Locale, "", maxArticles)
	if err != nil {
		return Reply{}, err
	}
	location, err := time.LoadLocation(services.Timezone)
	if err != nil {
		return Reply{}, err
	}
	today := now.In(location)

	question := assistant.Question{
		System:    instruction(conversation, services, articles, today),
		Turns:     turns(conversation.Messages),
		Schema:    answerSchema,
		MaxTokens: maxTokens,
	}
	raw, err := client.Ask(ctx, question)
	if err != nil {
		return Reply{}, err
	}
	var answer picked
	err = json.Unmarshal([]byte(raw), &answer)
	if err != nil || strings.TrimSpace(answer.Reply) == "" {
		return Reply{}, errFailed
	}

	reply := Reply{
		Text:        strings.TrimSpace(answer.Reply),
		Crisis:      answer.Crisis,
		Suggestions: []string{},
		Cards:       []Card{},
	}
	if answer.Crisis {
		return reply, nil
	}
	for _, suggestion := range answer.Suggestions {
		suggestion = strings.TrimSpace(suggestion)
		if suggestion != "" && len(reply.Suggestions) < maxSuggestions {
			reply.Suggestions = append(reply.Suggestions, suggestion)
		}
	}
	for _, item := range answer.Show {
		if len(reply.Cards) == maxCards {
			break
		}
		card, ok, err := fill(ctx, q, item, services, articles, today, now)
		if err != nil {
			return Reply{}, err
		}
		if ok {
			reply.Cards = append(reply.Cards, card)
		}
	}
	return reply, nil
}

// fill makes the card the model asked for from real data. False means there is none, so nothing is shown.
func fill(ctx context.Context, q db.Querier, item shown, services booking.PublicServices, articles []content.Article,
	today, now time.Time) (Card, bool, error) {
	switch item.Kind {
	case kindServices:
		return Card{Kind: kindServices, Services: services.Items}, len(services.Items) > 0, nil
	case kindTimes:
		index := slices.IndexFunc(services.Items, func(service booking.PublicService) bool {
			return service.Slug == item.Service
		})
		if index < 0 {
			return Card{}, false, nil
		}
		first := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
		availability, err := booking.PublicAvailability(ctx, q, item.Service, first, first.AddDate(0, 0, timesDays-1), now)
		var refused *apperr.Error
		if errors.As(err, &refused) {
			// Paused or changed since the list was read.
			return Card{}, false, nil
		}
		if err != nil {
			return Card{}, false, err
		}
		card := Card{
			Kind:     kindTimes,
			Service:  services.Items[index],
			Timezone: availability.Timezone,
			Days:     firstTimes(availability.Days),
		}
		return card, true, nil
	case kindArticle:
		index := slices.IndexFunc(articles, func(article content.Article) bool {
			return article.Slug == item.Article
		})
		if index < 0 {
			return Card{}, false, nil
		}
		return Card{Kind: kindArticle, Article: articles[index]}, true, nil
	case kindPage:
		known := slices.ContainsFunc(pages, func(page sitePage) bool { return page.Key == item.Page })
		return Card{Kind: kindPage, Page: item.Page}, known, nil
	}
	return Card{}, false, nil
}

func firstTimes(days []booking.SlotDay) []booking.SlotDay {
	days = days[:min(len(days), maxDays)]
	first := make([]booking.SlotDay, len(days))
	for i, day := range days {
		first[i] = booking.SlotDay{
			Date:  day.Date,
			Slots: day.Slots[:min(len(day.Slots), maxSlots)],
		}
	}
	return first
}
