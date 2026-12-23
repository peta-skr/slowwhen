// Package discord は、DiscordのWebhookにメッセージを送ります。
package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Limit は、1つのメッセージに書ける文字数の上限です。
const Limit = 2000

const maxAttempts = 3

// Webhook は、通知先です。
//
// URLを知っている人は誰でも投稿できるので、パスワードと同じ扱いが必要です。
// うっかりログに出しても中身が見えないよう、次の2つで守っています。
//   - String と GoString が、URLの代わりに決まった文字を返す
//   - URLをポインターで持つ(構造体ごと表示されても、番地しか出ない)
type Webhook struct {
	url    *url.URL
	client *http.Client
}

func (Webhook) String() string   { return "(WebhookのURLは非表示)" }
func (Webhook) GoString() string { return "(WebhookのURLは非表示)" }

// webhookURL は、Webhook URLの形です。canary と ptb は、Discordの先行版です。
var webhookURL = regexp.MustCompile(`^https://((canary|ptb)\.)?(discord|discordapp)\.com/api/(v[0-9]+/)?webhooks/[0-9]+/[^/?#]+$`)

// ParseWebhook は、文字列をWebhookとして読みます。
// 設定を間違えて、関係のない宛先にレポートを送るのを防ぎます。
func ParseWebhook(raw string) (Webhook, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || !webhookURL.MatchString(raw) {
		// url.Parse のエラーには元のURLが含まれるので、err は使わない。
		return Webhook{}, errors.New("DiscordのWebhook URLではありません(https://discord.com/api/webhooks/... の形が必要です)")
	}
	// wait=true を付けると、投稿が保存できたことまで確認してから応答が返る。
	u.RawQuery = "wait=true"

	return Webhook{url: u, client: &http.Client{
		Timeout: 10 * time.Second,
		// 転送先に従うと、POSTがGETに変わって「送っていないのに成功」になりうる。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Send は、メッセージを送ります。一時的な失敗なら、間をあけて送り直します。
func (w Webhook) Send(ctx context.Context, content string) error {
	body, err := json.Marshal(map[string]any{
		"content": content,
		// @everyone などが本文に紛れていても、誰にも通知を飛ばさない。
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
	if err != nil {
		return err
	}

	for attempt := 1; ; attempt++ {
		retryAfter, err := w.post(ctx, body)
		if err == nil {
			return nil
		}
		if retryAfter == 0 || attempt == maxAttempts {
			return fmt.Errorf("Discordに送れません(%d回試行): %w", attempt, err)
		}
		// 待っている間に制限時間が来るなら、待たずに諦める。
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= retryAfter {
			return fmt.Errorf("Discordに送れません(時間切れ): %w", err)
		}
		select {
		case <-time.After(retryAfter):
		case <-ctx.Done():
			return fmt.Errorf("Discordに送れません(中断): %w", err)
		}
	}
}

// post は1回だけ送ります。送り直す価値がある失敗なら、待つべき時間も返します。
func (w Webhook) post(ctx context.Context, body []byte) (retryAfter time.Duration, err error) {
	const defaultWait = 2 * time.Second

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url.String(), bytes.NewReader(body))
	if err != nil {
		return 0, errors.New("リクエストを作れません") // err にはURLが含まれうる
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "DiscordBot (https://github.com/peta-skr/slowwhen, 1.0)")

	res, err := w.client.Do(req)
	if err != nil {
		return defaultWait, withoutURL(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10)) // 読み切ると接続を再利用できる

	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return 0, nil
	case res.StatusCode == http.StatusTooManyRequests:
		// 送りすぎ。Discordが指定した秒数だけ待つ。
		if sec, err := strconv.ParseFloat(res.Header.Get("Retry-After"), 64); err == nil && sec > 0 {
			return time.Duration(sec * float64(time.Second)), errors.New(res.Status)
		}
		return defaultWait, errors.New(res.Status)
	case res.StatusCode >= 500:
		return defaultWait, errors.New(res.Status)
	case res.StatusCode == http.StatusUnauthorized, res.StatusCode == http.StatusNotFound:
		return 0, fmt.Errorf("%s: Webhookが削除されたか、URLが間違っています", res.Status)
	default:
		return 0, errors.New(res.Status)
	}
}

// withoutURL は、通信エラーからURLを取り除きます。
// net/http のエラーは `Post "https://discord.com/api/webhooks/...": 原因` という形で、
// そのままログに出すとURLが漏れます。
func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}
