package main

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/gotify/plugin-api"
)

const (
	defaultTelegramAPIBaseURL = "https://api.telegram.org"
	initialReconnectDelay     = 1 * time.Second
	maxReconnectDelay         = 30 * time.Second
	wsInitPollInterval        = 1 * time.Second
)

var (
	telegramBotTokenPattern = regexp.MustCompile(`(/bot)[^/\s"']+`)
	queryTokenPattern       = regexp.MustCompile(`([?&]token=)[^&\s"']+`)
)

// GetGotifyPluginInfo returns gotify plugin info
func GetGotifyPluginInfo() plugin.Info {
	return plugin.Info{
		Version:     "1.0",
		Author:      "Anh Bui",
		Name:        "Gotify 2 Telegram",
		Description: "Telegram message fowarder for gotify",
		ModulePath:  "https://github.com/anhbh310/gotify2telegram",
	}
}

// Plugin is the plugin instance
type Plugin struct {
	ws                  *websocket.Conn
	msgHandler          plugin.MessageHandler
	debugLogger         *log.Logger
	chatid              string
	telegram_bot_token  string
	gotify_client_token string
	gotify_host         string
	telegramAPIBaseURL  string
	httpClient          *http.Client
}

type GotifyMessage struct {
	Id       uint32
	Appid    uint32
	Message  string
	Title    string
	Priority uint32
	Date     string
}

type Payload struct {
	ChatID string `json:"chat_id"`
	Text   string `json:"text"`
}

func redactSecrets(s string, secrets ...string) string {
	redacted := s
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		redacted = strings.ReplaceAll(redacted, secret, "***")
		if escaped := url.QueryEscape(secret); escaped != "" && escaped != secret {
			redacted = strings.ReplaceAll(redacted, escaped, "***")
		}
	}
	redacted = telegramBotTokenPattern.ReplaceAllString(redacted, "${1}***")
	redacted = queryTokenPattern.ReplaceAllString(redacted, "${1}***")
	return redacted
}

func (p *Plugin) redact(s string) string {
	return redactSecrets(s, p.telegram_bot_token, p.gotify_client_token)
}

func nextReconnectDelay(current time.Duration) time.Duration {
	if current < initialReconnectDelay {
		return initialReconnectDelay
	}
	next := current * 2
	if next > maxReconnectDelay {
		return maxReconnectDelay
	}
	return next
}

func (p *Plugin) send_msg_to_telegram(msg string) {
	step_size := 4090
	sending_message := ""
	apiBase := p.telegramAPIBaseURL
	if apiBase == "" {
		apiBase = defaultTelegramAPIBaseURL
	}
	client := p.httpClient
	if client == nil {
		client = http.DefaultClient
	}

	for i := 0; i < len(msg); i += step_size {
		if i+step_size < len(msg) {
			sending_message = msg[i : i+step_size]
		} else {
			sending_message = msg[i:len(msg)]
		}

		data := Payload{
			ChatID: p.chatid,
			Text:   sending_message,
		}
		payloadBytes, err := json.Marshal(data)
		if err != nil {
			p.debugLogger.Printf("Failed to marshal Telegram payload: %s\n", p.redact(err.Error()))
			return
		}
		body := bytes.NewBuffer(payloadBytes)

		req, err := http.NewRequest("POST", apiBase+"/bot"+p.telegram_bot_token+"/sendMessage", body)
		if err != nil {
			p.debugLogger.Printf("Failed to create Telegram request: %s\n", p.redact(err.Error()))
			return
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := client.Do(req)
		if err != nil {
			p.debugLogger.Printf("Failed to send Telegram request: %s\n", p.redact(err.Error()))
			return
		}
		p.debugLogger.Println("HTTP request was sent successfully")

		if resp.StatusCode == http.StatusOK {
			p.debugLogger.Println("The message was forwarded successfully to Telegram")
		} else {
			p.debugLogger.Printf("Telegram API returned non-200 status: %d\n", resp.StatusCode)
		}

		resp.Body.Close()
	}
}

func (p *Plugin) connect_websocket() {
	delay := initialReconnectDelay
	for {
		ws, _, err := websocket.DefaultDialer.Dial(p.gotify_host, nil)
		if err == nil {
			p.ws = ws
			break
		}
		p.debugLogger.Printf("Cannot connect to websocket: %s (retrying in %s)\n", p.redact(err.Error()), delay)
		time.Sleep(delay)
		delay = nextReconnectDelay(delay)
	}
	p.debugLogger.Println("WebSocket connected successfully, ready for forwarding")
}

func (p *Plugin) get_websocket_msg(url string, token string) {
	p.gotify_client_token = token
	p.gotify_host = url + "/stream?token=" + token
	p.chatid = os.Getenv("TELEGRAM_CHAT_ID")
	p.telegram_bot_token = os.Getenv("TELEGRAM_BOT_TOKEN")
	p.debugLogger.Println("Telegram forwarder initialized")

	go p.connect_websocket()

	for {
		msg := &GotifyMessage{}
		if p.ws == nil {
			time.Sleep(wsInitPollInterval)
			continue
		}
		err := p.ws.ReadJSON(msg)
		if err != nil {
			p.debugLogger.Printf("Error while reading websocket: %s\n", p.redact(err.Error()))
			_ = p.ws.Close()
			p.connect_websocket()
			continue
		}
		p.send_msg_to_telegram(msg.Date + "\n" + msg.Title + "\n\n" + msg.Message)
	}
}

// SetMessageHandler implements plugin.Messenger
// Invoked during initialization
func (p *Plugin) SetMessageHandler(h plugin.MessageHandler) {
	p.debugLogger = log.New(os.Stdout, "Gotify 2 Telegram: ", log.Lshortfile)
	p.msgHandler = h
}

func (p *Plugin) Enable() error {
	go p.get_websocket_msg(os.Getenv("GOTIFY_HOST"), os.Getenv("GOTIFY_CLIENT_TOKEN"))
	return nil
}

// Disable implements plugin.Plugin
func (p *Plugin) Disable() error {
	if p.ws != nil {
		p.ws.Close()
	}
	return nil
}

// NewGotifyPluginInstance creates a plugin instance for a user context.
func NewGotifyPluginInstance(ctx plugin.UserContext) plugin.Plugin {
	return &Plugin{}
}

func main() {
	panic("this should be built as go plugin")
}
