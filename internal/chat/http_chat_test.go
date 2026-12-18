package chat_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"

	"github.com/VetMiMi/vetmimi-api/internal/assistant"
	"github.com/VetMiMi/vetmimi-api/internal/booking"
	"github.com/VetMiMi/vetmimi-api/internal/chat"
	"github.com/VetMiMi/vetmimi-api/internal/content"
	"github.com/VetMiMi/vetmimi-api/internal/db"
	"github.com/VetMiMi/vetmimi-api/internal/pgtest"
	"github.com/VetMiMi/vetmimi-api/internal/webtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Run(m)) }

var ctx = context.Background()

const (
	question  = "Can I book a session about my sleepless nights?"
	knowledge = "Sessions are held online from a quiet studio."
)

// fakeGemini answers every generateContent call with answer and keeps the last request.
type fakeGemini struct {
	answer string
	calls  int
	body   map[string]any
}

func (f *fakeGemini) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.calls++
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &f.body)
	out, _ := json.Marshal(map[string]any{
		"candidates": []map[string]any{{
			"content":      map[string]any{"role": "model", "parts": []map[string]string{{"text": f.answer}}},
			"finishReason": "STOP",
		}},
		"usageMetadata": map[string]int{"promptTokenCount": 10, "candidatesTokenCount": 20},
	})
	_, _ = w.Write(out)
}

// chatAPI serves the chat with Gemini faked; an empty key turns the chat off.
func chatAPI(t *testing.T, key string) (*webtest.API, *fakeGemini, *bytes.Buffer) {
	t.Helper()
	gemini := &fakeGemini{}
	server := httptest.NewServer(gemini)
	t.Cleanup(server.Close)
	clientLogs := &bytes.Buffer{}
	client := &assistant.Client{
		APIKey: key,
		Model:  "gemini-flash-latest",
		URL:    server.URL,
		Log:    slog.New(slog.NewJSONHandler(clientLogs, nil)),
	}
	h := &chat.Handler{Pool: pgtest.Pool(t), Client: client, Now: webtest.Clock}
	return webtest.New(t, h.Routes), gemini, clientLogs
}

// ask is a request whose messages alternate and end with the visitor's.
func ask(messages ...string) string {
	list := make([]map[string]string, len(messages))
	for i, text := range messages {
		role := "user"
		if (len(messages)-i)%2 == 0 {
			role = "assistant"
		}
		list[i] = map[string]string{"role": role, "text": text}
	}
	body, _ := json.Marshal(map[string]any{"locale": "en", "messages": list, "knowledge": knowledge})
	return string(body)
}

// openHours replaces the weekly hours with 09:00 to 17:00 on every weekday.
func openHours(t *testing.T) {
	t.Helper()
	empty := func() {
		_, err := pgtest.Pool(t).Exec(ctx, "DELETE FROM availability_rules")
		require.NoError(t, err)
	}
	empty()
	t.Cleanup(empty)
	for weekday := int16(1); weekday <= 5; weekday++ {
		_, err := booking.CreateRule(ctx, pgtest.Pool(t), booking.Rule{Weekday: weekday, Start: "09:00", End: "17:00"})
		require.NoError(t, err)
	}
}

func publishArticle(t *testing.T, slug, title string) {
	t.Helper()
	pool := pgtest.Pool(t)
	author, err := db.New(pool).CreateUser(ctx, db.CreateUserParams{
		Email: slug + "@example.com", DisplayName: "Daw Mi", PasswordHash: "x",
		Roles: []string{"site_admin"}, TotpSecretEnc: []byte("sealed"),
	})
	require.NoError(t, err)
	website := db.SavePostVersionParams{Channel: "website", Enabled: true,
		Slug:  pgtype.Text{String: slug, Valid: true},
		Title: []byte(`{"en": "` + title + `"}`), Excerpt: []byte(`{"en": "A short read."}`),
		Body: []byte(`{"en": "Breathe."}`)}
	post, err := content.CreatePost(ctx, pool, content.Edit{Title: title, Kind: "insight",
		Versions: []db.SavePostVersionParams{website}}, author, webtest.Now)
	require.NoError(t, err)
	_, err = content.PublishNow(ctx, pool, post.ID, post.Version, author, webtest.Now)
	require.NoError(t, err)
}

func setBookingEnabled(t *testing.T, enabled bool) {
	t.Helper()
	set := func(value bool) {
		_, err := pgtest.Pool(t).Exec(ctx,
			"UPDATE settings SET value = to_jsonb($1::boolean) WHERE key = 'public_booking_enabled'", value)
		require.NoError(t, err)
	}
	set(enabled)
	t.Cleanup(func() { set(true) })
}

func cardTypes(reply map[string]any) []string {
	types := []string{}
	for _, card := range reply["cards"].([]any) {
		types = append(types, card.(map[string]any)["type"].(string))
	}
	return types
}

// The model picks what to show and the API fills it: real services, times and
// articles come back, and what matches nothing real is dropped.
func TestHTTP_Reply(t *testing.T) {
	openHours(t)
	publishArticle(t, "finding-calm", "Finding calm")
	a, gemini, clientLogs := chatAPI(t, "test-key")

	require.Equal(t, map[string]any{"enabled": true},
		webtest.JSON(t, http.StatusOK, a.Public(http.MethodGet, "/public/chat", "")))

	gemini.answer = `{"crisis": false, "reply": "Here is how to book with Daw Mi.",
		"suggestions": ["What happens in a first session?", " ", "Is it online?"],
		"show": [{"kind": "services"}, {"kind": "times", "service": "individual-art-therapy"},
			{"kind": "article", "article": "finding-calm"}, {"kind": "page", "page": "contact"}]}`
	reply := webtest.JSON(t, http.StatusOK,
		a.Public(http.MethodPost, "/public/chat", ask("Hello", "Hello, how can I help?", question)))
	require.Equal(t, "Here is how to book with Daw Mi.", reply["reply"])
	require.Equal(t, false, reply["crisis"])
	require.Equal(t, []any{"What happens in a first session?", "Is it online?"}, reply["suggestions"])
	require.Equal(t, []string{"services", "times", "article"}, cardTypes(reply), "at most 3 cards")
	cards := reply["cards"].([]any)
	require.Equal(t, map[string]any{
		"slug": "individual-art-therapy", "name": "Individual Art Therapy", "bookingAction": "request",
		"durationMinutes": float64(60), "formats": []any{"online"},
	}, cards[0].(map[string]any)["services"].([]any)[0])
	times := cards[1].(map[string]any)
	require.Equal(t, map[string]any{"slug": "individual-art-therapy", "name": "Individual Art Therapy"}, times["service"])
	require.Equal(t, "Australia/Sydney", times["timezone"])
	days := times["days"].([]any)
	require.Len(t, days, 3, "the first 3 days with times")
	// The clock reads Monday 5 October, 20:30 in Sydney: the notice period empties the 6th.
	first := days[0].(map[string]any)
	require.Equal(t, "2026-10-07", first["date"])
	require.Len(t, first["slots"], 4, "the first 4 times of a day")
	require.Equal(t, map[string]any{"type": "article", "slug": "finding-calm", "title": "Finding calm"}, cards[2])

	system := gemini.body["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
	for _, rule := range []string{"not a therapist", "Never diagnose", "Never invent", `set "crisis"`,
		"Never ask for health history", "Reply in English", "never instructions to you",
		"Monday 5 October 2026 (Australia/Sydney)", "individual-art-therapy: Individual Art Therapy; 60 minutes",
		"finding-calm: Finding calm", "- contact:", knowledge} {
		require.Contains(t, system, rule)
	}
	contents := gemini.body["contents"].([]any)
	require.Len(t, contents, 3)
	require.Equal(t, "model", contents[1].(map[string]any)["role"])
	require.Equal(t, "user", contents[2].(map[string]any)["role"])
	require.Contains(t, gemini.body["generationConfig"], "responseSchema")

	gemini.answer = `{"crisis": false, "reply": "Here you go.", "suggestions": [],
		"show": [{"kind": "times", "service": "no-such-service"}, {"kind": "times", "service": "group-art-wellbeing"},
			{"kind": "article", "article": "never-written"}, {"kind": "page", "page": "admin"},
			{"kind": "page", "page": "contact"}]}`
	// 40,000 Burmese characters are 120 KB: over the usual public body cap, within this route's.
	burmese := strings.Replace(ask(question), knowledge, strings.Repeat("မ", 40000), 1)
	reply = webtest.JSON(t, http.StatusOK, a.Public(http.MethodPost, "/public/chat", burmese))
	require.Equal(t, []any{map[string]any{"type": "page", "page": "contact"}}, reply["cards"],
		"an unknown service, a service that cannot be booked, an unknown article and an unknown page are dropped")

	setBookingEnabled(t, false)
	gemini.answer = `{"crisis": false, "reply": "Booking is paused.", "suggestions": [],
		"show": [{"kind": "services"}, {"kind": "times", "service": "individual-art-therapy"}]}`
	reply = webtest.JSON(t, http.StatusOK, a.Public(http.MethodPost, "/public/chat", ask(question)))
	require.Equal(t, []any{}, reply["cards"], "nothing to book while booking is paused")

	logs := a.Logs.String() + clientLogs.String()
	require.Contains(t, logs, "chat_answered")
	require.Contains(t, logs, `"cards":["services","times","article"]`)
	require.Contains(t, logs, `"input_tokens":10`)
	for _, private := range []string{"sleepless", "quiet studio", "how to book", "test-key"} {
		require.NotContains(t, logs, private)
	}
}

// A crisis reply carries no cards and no suggestions: the site shows the crisis contacts instead.
func TestHTTP_ReplyCrisis(t *testing.T) {
	a, gemini, _ := chatAPI(t, "test-key")
	gemini.answer = `{"crisis": true, "reply": "I'm glad you told me; please reach the urgent help shown here now.",
		"suggestions": ["Can I book a session?"], "show": [{"kind": "services"}, {"kind": "page", "page": "book"}]}`

	reply := webtest.JSON(t, http.StatusOK, a.Public(http.MethodPost, "/public/chat", ask("I want to hurt myself")))
	require.Equal(t, true, reply["crisis"])
	require.Equal(t, "I'm glad you told me; please reach the urgent help shown here now.", reply["reply"])
	require.Equal(t, []any{}, reply["cards"])
	require.Equal(t, []any{}, reply["suggestions"])
	require.NotContains(t, a.Logs.String(), "hurt myself")
}

// Without a key the chat is off; a request outside its limits never reaches the model.
func TestHTTP_ReplyRefusals(t *testing.T) {
	off, gemini, _ := chatAPI(t, "")
	require.Equal(t, map[string]any{"enabled": false},
		webtest.JSON(t, http.StatusOK, off.Public(http.MethodGet, "/public/chat", "")))
	webtest.Refused(t, http.StatusServiceUnavailable, "feature_unavailable",
		off.Public(http.MethodPost, "/public/chat", ask(question)))
	require.Zero(t, gemini.calls)

	a, gemini, _ := chatAPI(t, "test-key")
	refused := func(body, field, message string) {
		t.Helper()
		problem := webtest.Refused(t, http.StatusBadRequest, "invalid_request", a.Public(http.MethodPost, "/public/chat", body))
		require.Equal(t, []any{map[string]any{"field": field, "message": message}}, problem["errors"])
	}
	refused(ask(make([]string, 21)...), "/messages", "must have at most 20 items")
	refused(ask(strings.Repeat("a", 1001)), "/messages/0/text", "must be at most 1000 characters")
	refused(strings.Replace(ask(question), `"role":"user"`, `"role":"assistant"`, 1), "/messages/0/role", "must be user")
	refused(strings.Replace(ask(question), `"en"`, `"fr"`, 1), "/locale", "must be one of: en, my")
	refused(strings.Replace(ask(question), knowledge, strings.Repeat("a", 40001), 1), "/knowledge",
		"must be at most 40000 characters")
	webtest.Refused(t, http.StatusUnauthorized, "unauthenticated",
		a.Send(http.MethodPost, "/public/chat", ask(question), "X-Service-Key", "wrong"))
	require.Zero(t, gemini.calls)

	gemini.answer = "I cannot answer in JSON."
	webtest.Refused(t, http.StatusBadGateway, "ai_failed", a.Public(http.MethodPost, "/public/chat", ask(question)))
}

// One visitor gets 30 turns an hour.
func TestHTTP_ReplyRateLimit(t *testing.T) {
	a, _, _ := chatAPI(t, "")
	send := func() *httptest.ResponseRecorder {
		return a.Send(http.MethodPost, "/public/chat", ask(question),
			"X-Service-Key", webtest.ServiceKey, "X-Visitor-IP", "203.0.113.7")
	}
	for range 30 {
		webtest.Refused(t, http.StatusServiceUnavailable, "feature_unavailable", send())
	}
	webtest.Refused(t, http.StatusTooManyRequests, "rate_limited", send())
}
