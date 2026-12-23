package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const (
	secret  = "SECRET-TOKEN"
	testURL = "https://discord.com/api/webhooks/123/" + secret
)

// fakeTransport は、通信する代わりに、決めておいた応答を順に返します。
type fakeTransport struct {
	replies []func() (*http.Response, error)
	times   []time.Time
	bodies  []string
	urls    []string
}

func (f *fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	f.bodies = append(f.bodies, string(body))
	f.urls = append(f.urls, req.URL.String())
	f.times = append(f.times, time.Now())
	return f.replies[len(f.times)-1]()
}

func reply(code int, header ...string) func() (*http.Response, error) {
	return func() (*http.Response, error) {
		h := http.Header{}
		for i := 0; i < len(header); i += 2 {
			h.Set(header[i], header[i+1])
		}
		return &http.Response{
			StatusCode: code, Status: fmt.Sprintf("%d %s", code, http.StatusText(code)),
			Header: h, Body: io.NopCloser(strings.NewReader("{}")),
		}, nil
	}
}

func broken() (*http.Response, error) { return nil, errors.New("connection refused") }

func newTestWebhook(t *testing.T, replies ...func() (*http.Response, error)) (Webhook, *fakeTransport) {
	t.Helper()
	w, err := ParseWebhook(testURL)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeTransport{replies: replies}
	w.client.Transport = fake
	return w, fake
}

func TestSend(t *testing.T) {
	w, fake := newTestWebhook(t, reply(200))
	if err := w.Send(t.Context(), "こんにちは @everyone"); err != nil {
		t.Fatal(err)
	}
	if fake.urls[0] != testURL+"?wait=true" {
		t.Error("宛先が違う")
	}
	var sent struct {
		Content  string
		Mentions struct{ Parse []string } `json:"allowed_mentions"`
	}
	if err := json.Unmarshal([]byte(fake.bodies[0]), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Content != "こんにちは @everyone" || sent.Mentions.Parse == nil || len(sent.Mentions.Parse) != 0 {
		t.Errorf("送った内容: %s", fake.bodies[0])
	}
}

// 失敗の種類ごとに、送り直す回数と待ち時間が正しいこと。
// synctest の中では時計が偽物になり、待ち時間が一瞬で過ぎる。
func TestSendRetry(t *testing.T) {
	tests := map[string]struct {
		replies []func() (*http.Response, error)
		waits   []time.Duration
		ok      bool
	}{
		"混雑なら指定された秒数を待つ":    {[]func() (*http.Response, error){reply(429, "Retry-After", "7"), reply(200)}, []time.Duration{7 * time.Second}, true},
		"小数の秒数も読める":         {[]func() (*http.Response, error){reply(429, "Retry-After", "0.5"), reply(200)}, []time.Duration{500 * time.Millisecond}, true},
		"秒数が無ければ2秒待つ":       {[]func() (*http.Response, error){reply(429), reply(200)}, []time.Duration{2 * time.Second}, true},
		"相手側の障害と通信エラーは送り直す": {[]func() (*http.Response, error){reply(503), broken, reply(200)}, []time.Duration{2 * time.Second, 2 * time.Second}, true},
		"3回だめなら諦める":         {[]func() (*http.Response, error){broken, broken, broken}, []time.Duration{2 * time.Second, 2 * time.Second}, false},
		"URLが無効なら送り直さない":    {[]func() (*http.Response, error){reply(404)}, nil, false},
		"内容の誤りなら送り直さない":     {[]func() (*http.Response, error){reply(400)}, nil, false},
		"転送には従わない":          {[]func() (*http.Response, error){reply(302, "Location", "https://example.com/")}, nil, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, fake := newTestWebhook(t, tt.replies...)
				err := w.Send(t.Context(), "x")

				if (err == nil) != tt.ok {
					t.Errorf("err = %v", err)
				}
				if err != nil && strings.Contains(err.Error(), secret) {
					t.Error("エラーにURLが含まれている")
				}
				if len(fake.times) != len(tt.replies) {
					t.Fatalf("%d回送った", len(fake.times))
				}
				for i, want := range tt.waits {
					if got := fake.times[i+1].Sub(fake.times[i]); got != want {
						t.Errorf("%d回目のあと %v 待った。正しくは %v", i+1, got, want)
					}
				}
			})
		})
	}
}

// 長く待つよう指示されても、制限時間を使い切らずにすぐ諦めること。
func TestSendGivesUpBeforeDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		start := time.Now()
		w, _ := newTestWebhook(t, reply(429, "Retry-After", "3600"))
		if err := w.Send(ctx, "x"); err == nil {
			t.Error("失敗になっていない")
		}
		if waited := time.Since(start); waited != 0 {
			t.Errorf("%v 待ってしまった", waited)
		}
	})
}

func TestParseWebhook(t *testing.T) {
	for _, ok := range []string{testURL, "  " + testURL + "\n", "https://discordapp.com/api/webhooks/1/a", "https://ptb.discord.com/api/v10/webhooks/1/a_b-c"} {
		if _, err := ParseWebhook(ok); err != nil {
			t.Errorf("正しいURLを拒否した: %v", err)
		}
	}
	for _, bad := range []string{
		"", secret,
		"http://discord.com/api/webhooks/1/" + secret,
		"https://example.com/api/webhooks/1/" + secret,
		"https://discord.com.example.com/api/webhooks/1/" + secret,
		"https://discord.com@example.com/api/webhooks/1/" + secret,
		"https://discord.com:8443/api/webhooks/1/" + secret,
		"https://discord.com/channels/1/" + secret,
		"https://discord.com/api/webhooks/1/" + secret + "/slack",
		"https://discord.com/api/webhooks/1/" + secret + "\x7f", // url.Parse が失敗する
	} {
		_, err := ParseWebhook(bad)
		if err == nil {
			t.Errorf("誤ったURLを受け入れた: %q", bad)
		} else if strings.Contains(err.Error(), secret) {
			t.Error("エラーにURLが含まれている")
		}
	}
}

// どんな出し方をしても、URLが表示されないこと。
func TestWebhookIsHidden(t *testing.T) {
	w, _ := newTestWebhook(t)
	inside := struct{ hook Webhook }{w}

	var logs bytes.Buffer
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("x", "a", w, "b", inside)
	slog.New(slog.NewTextHandler(&logs, nil)).Info("x", "a", w, "b", inside)

	out := logs.String() + fmt.Sprintf("%v %+v %#v %s %v %+v %#v", w, w, w, w, inside, inside, inside)
	if strings.Contains(out, secret) {
		t.Errorf("URLが漏れている: %s", out)
	}
}
