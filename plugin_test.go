package main

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type errRoundTripper struct {
	err error
}

func (rt errRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return nil, errors.New("Post \"" + req.URL.String() + "\": " + rt.err.Error())
}

func TestRedactSecrets(t *testing.T) {
	botToken := "example-bot-token-placeholder"
	clientToken := "example-client-token-placeholder"

	cases := []struct {
		name      string
		input     string
		wantSub   []string
		forbidSub []string
	}{
		{
			name:      "telegram URL error preserves reason and hides bot token",
			input:     `Post "https://api.telegram.org/bot` + botToken + `/sendMessage": dial tcp: i/o timeout`,
			wantSub:   []string{`https://api.telegram.org/bot***/sendMessage`, `dial tcp: i/o timeout`},
			forbidSub: []string{botToken},
		},
		{
			name:      "websocket URL error preserves reason and hides client token",
			input:     `dial ws://127.0.0.1:80/stream?token=` + clientToken + `: connection refused`,
			wantSub:   []string{`ws://127.0.0.1:80/stream?token=***`, `connection refused`},
			forbidSub: []string{clientToken},
		},
		{
			name:      "pattern redaction works even when secrets are not passed",
			input:     `GET https://api.telegram.org/botunknown-token/sendMessage?token=other-secret failed`,
			wantSub:   []string{`/bot***/sendMessage?token=***`, `failed`},
			forbidSub: []string{`unknown-token`, `other-secret`},
		},
		{
			name:      "URL-escaped secret is also redacted",
			input:     `error with token=example%3Abot%2Fsecret in query`,
			wantSub:   []string{`***`, `in query`},
			forbidSub: []string{`example%3Abot%2Fsecret`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := redactSecrets(tc.input, botToken, clientToken, "example:bot/secret")
			for _, w := range tc.wantSub {
				if !strings.Contains(got, w) {
					t.Errorf("redactSecrets() = %q, want substring %q", got, w)
				}
			}
			for _, f := range tc.forbidSub {
				if strings.Contains(got, f) {
					t.Errorf("redactSecrets() = %q, must not contain %q", got, f)
				}
			}
		})
	}
}

func TestNextReconnectDelay(t *testing.T) {
	got := []time.Duration{}
	d := initialReconnectDelay
	for i := 0; i < 7; i++ {
		got = append(got, d)
		d = nextReconnectDelay(d)
	}

	want := []time.Duration{
		1 * time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		30 * time.Second,
		30 * time.Second,
	}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("step %d: got %s, want %s", i, got[i], want[i])
		}
	}
}

func TestSendMsgToTelegramSanitizesLogs(t *testing.T) {
	const (
		fakeBotToken = "example-bot-token-placeholder"
		fakeChatID   = "example-chat-id"
		secretBody   = "sensitive-message-payload"
		secretResp   = "sensitive-response-body"
	)

	t.Run("non-200 logs status only without request or response body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(secretResp))
		}))
		defer srv.Close()

		var logBuf bytes.Buffer
		p := &Plugin{
			debugLogger:        log.New(&logBuf, "Gotify 2 Telegram: ", 0),
			chatid:             fakeChatID,
			telegram_bot_token: fakeBotToken,
			telegramAPIBaseURL: srv.URL,
			httpClient:         srv.Client(),
		}

		p.send_msg_to_telegram(secretBody)
		out := logBuf.String()

		if !strings.Contains(out, "Telegram API returned non-200 status: 400") {
			t.Errorf("expected non-200 status log, got: %q", out)
		}
		for _, forbidden := range []string{fakeBotToken, fakeChatID, secretBody, secretResp, "Request", "Response"} {
			if strings.Contains(out, forbidden) {
				t.Errorf("log output must not contain %q, got: %q", forbidden, out)
			}
		}
	})

	t.Run("transport error preserves reason and redacts bot token", func(t *testing.T) {
		var logBuf bytes.Buffer
		p := &Plugin{
			debugLogger:        log.New(&logBuf, "Gotify 2 Telegram: ", 0),
			chatid:             fakeChatID,
			telegram_bot_token: fakeBotToken,
			httpClient: &http.Client{
				Transport: errRoundTripper{err: errors.New("connection reset by peer")},
			},
		}

		p.send_msg_to_telegram("hello")
		out := logBuf.String()

		if !strings.Contains(out, "connection reset by peer") {
			t.Errorf("expected error reason in log, got: %q", out)
		}
		if !strings.Contains(out, "/bot***/sendMessage") {
			t.Errorf("expected redacted bot path in log, got: %q", out)
		}
		if strings.Contains(out, fakeBotToken) {
			t.Errorf("log output must not contain bot token, got: %q", out)
		}
	})

	t.Run("200 OK logs success without leaking secrets", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		var logBuf bytes.Buffer
		p := &Plugin{
			debugLogger:        log.New(&logBuf, "Gotify 2 Telegram: ", 0),
			chatid:             fakeChatID,
			telegram_bot_token: fakeBotToken,
			telegramAPIBaseURL: srv.URL,
			httpClient:         srv.Client(),
		}

		p.send_msg_to_telegram(secretBody)
		out := logBuf.String()

		if !strings.Contains(out, "The message was forwarded successfully to Telegram") {
			t.Errorf("expected success log, got: %q", out)
		}
		for _, forbidden := range []string{fakeBotToken, fakeChatID, secretBody} {
			if strings.Contains(out, forbidden) {
				t.Errorf("log output must not contain %q, got: %q", forbidden, out)
			}
		}
	})
}
