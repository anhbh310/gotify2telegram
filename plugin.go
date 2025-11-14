package main

import (
    "bytes"
    "encoding/json"
    "io"
    "log"
    "net/http"
    "net/http/httputil"
    "os"
    "strings"
    "time"

    "github.com/gotify/plugin-api"
    "github.com/gorilla/websocket"
)

// GetGotifyPluginInfo returns gotify plugin info
func GetGotifyPluginInfo() plugin.Info {
    return plugin.Info{
        Version:     "1.0",
        Author:      "Anh Bui",
        Name:        "Gotify 2 Telegram",
        Description: "Telegram message forwarder for gotify",
        ModulePath:  "https://github.com/anhbh310/gotify2telegram",
    }
}

// Plugin is the plugin instance
type Plugin struct {
    ws                 *websocket.Conn
    msgHandler         plugin.MessageHandler
    debugLogger        *log.Logger
    chatids            []string
    telegram_bot_token string
    gotify_host        string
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

func (p *Plugin) send_msg_to_telegram(msg string) {
    step_size := 4090
    
    var messageParts []string
    for i := 0; i < len(msg); i += step_size {
        if i+step_size < len(msg) {
            messageParts = append(messageParts, msg[i:i+step_size])
        } else {
            messageParts = append(messageParts, msg[i:len(msg)])
        }
    }

    for _, chatID := range p.chatids {
        chatID = strings.TrimSpace(chatID)
        if chatID == "" {
            continue
        }
        
        for _, sending_message := range messageParts {
            data := Payload{
                ChatID: chatID,
                Text:   sending_message,
            }
            payloadBytes, err := json.Marshal(data)
            if err != nil {
                p.debugLogger.Printf("Create json false for chat_id %s: %v\n", chatID, err)
                continue
            }
            body := bytes.NewBuffer(payloadBytes)
            backup_body := bytes.NewBuffer(payloadBytes)

            req, err := http.NewRequest("POST", "https://api.telegram.org/bot"+p.telegram_bot_token+"/sendMessage", body)
            if err != nil {
                p.debugLogger.Printf("Create request false for chat_id %s: %v\n", chatID, err)
                continue
            }
            req.Header.Set("Content-Type", "application/json")

            resp, err := http.DefaultClient.Do(req)
            if err != nil {
                p.debugLogger.Printf("Send request false for chat_id %s: %v\n", chatID, err)
                continue
            }

            if resp.StatusCode == http.StatusOK {
                p.debugLogger.Printf("The message was forwarded successfully to Telegram for chat_id %s\n", chatID)
            } else {
                // Log info for debugging
                p.debugLogger.Printf("============== Request for chat_id %s ==============\n", chatID)
                pretty_print, err := httputil.DumpRequest(req, true)
                if err != nil {
                    p.debugLogger.Printf("%v\n", err)
                }
                p.debugLogger.Printf(string(pretty_print))
                p.debugLogger.Printf("%v\n", backup_body)

                p.debugLogger.Println("============== Response ==============")
                bodyBytes, err := io.ReadAll(resp.Body)
                if err != nil {
                    p.debugLogger.Printf("Error reading response body: %v\n", err)
                } else {
                    p.debugLogger.Printf("%v\n", string(bodyBytes))
                }
            }
            resp.Body.Close()
            
            time.Sleep(100 * time.Millisecond)
        }
        
        p.debugLogger.Printf("Completed sending messages to chat_id: %s\n", chatID)
    }
}

func (p *Plugin) connect_websocket() {
    for {
        ws, _, err := websocket.DefaultDialer.Dial(p.gotify_host, nil)
        if err == nil {
            p.ws = ws
            break
        }
        p.debugLogger.Printf("Cannot connect to websocket: %v\n", err)
        time.Sleep(5 * time.Second)
    }
    p.debugLogger.Println("WebSocket connected successfully, ready for forwarding")
}

func (p *Plugin) get_websocket_msg(url string, token string) {
    p.gotify_host = url + "/stream?token=" + token
    
    chatidsStr := os.Getenv("TELEGRAM_CHAT_ID")
    p.chatids = strings.Split(chatidsStr, ",")
    p.debugLogger.Printf("Number of chat_ids: %d\n", len(p.chatids))
    for i, chatid := range p.chatids {
        p.chatids[i] = strings.TrimSpace(chatid)
        p.debugLogger.Printf("chat_id %d: %s\n", i+1, p.chatids[i])
    }
    
    p.telegram_bot_token = os.Getenv("TELEGRAM_BOT_TOKEN")
    p.debugLogger.Printf("Bot token: %v\n", p.telegram_bot_token)

    go p.connect_websocket()

    for {
        msg := &GotifyMessage{}
        if p.ws == nil {
            time.Sleep(3 * time.Second)
            continue
        }
        err := p.ws.ReadJSON(msg)
        if err != nil {
            p.debugLogger.Printf("Error while reading websocket: %v\n", err)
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
