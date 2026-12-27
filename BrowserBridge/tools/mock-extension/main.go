package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/coder/websocket"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

func main() {
	wsURL := flag.String("ws-url", "ws://127.0.0.1:19210/ext/v1", "Gateway WebSocket URL")
	clientID := flag.String("client-id", "mock_chrome_1", "ClientInstanceID")
	browser := flag.String("browser", "chrome", "Browser type (chrome|safari)")
	deviceToken := flag.String("device-token", "", "Paired Chrome deviceToken")
	safariToken := flag.String("safari-token", "", "Safari App Group rotating token")
	pairCode := flag.String("pair-code", "", "Optional 6-digit pairing code for first-time pairing")
	autoAcceptExt := flag.Bool("auto-accept-external", true, "Auto-accept task.external_request from Manus/external MCP clients")
	approvalDecision := flag.String("approval", "approve", "Decision for approval.request (approve|reject|takeover)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	headers := http.Header{}
	if *safariToken != "" {
		headers.Set("X-VoiceInput-Safari-Token", *safariToken)
	} else {
		headers.Set("Origin", "chrome-extension://mockvoiceinputextension")
	}

	conn, _, err := websocket.Dial(ctx, *wsURL, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		fmt.Fprintf(os.Stderr, "dial %s failed: %v\n", *wsURL, err)
		os.Exit(1)
	}
	defer conn.Close(websocket.StatusNormalClosure, "bye")

	var writeMu sync.Mutex
	sendEnv := func(env protocol.Envelope) error {
		b, err := env.Encode()
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.Write(ctx, websocket.MessageText, b)
	}

	sendHello := func(tok string) error {
		env, err := protocol.NewEnvelope(protocol.TypeHello, protocol.HelloPayload{
			ClientInstanceID: *clientID,
			BrowserType:      *browser,
			ExtensionVersion: "0.1.0-mock",
			Transport:        "websocket",
			DeviceToken:      tok,
			SafariToken:      *safariToken,
			Windows: []protocol.WindowSummary{
				{WindowID: 1, Focused: true, ActiveTabID: 101},
			},
		})
		if err != nil {
			return err
		}
		return sendEnv(env)
	}

	if err := sendHello(*deviceToken); err != nil {
		fmt.Fprintf(os.Stderr, "send hello failed: %v\n", err)
		os.Exit(1)
	}

	cmdCache := make(map[string]protocol.CommandResultPayload)
	snapSeq := 0
	nextTabID := 200

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		env, err := protocol.DecodeEnvelope(data)
		if err != nil {
			continue
		}

		switch env.Type {
		case protocol.TypePairChallenge:
			if *pairCode == "" {
				fmt.Fprintln(os.Stderr, "received pair.challenge; re-run with --pair-code=<6-digits>")
				os.Exit(2)
			}
			confirm, _ := protocol.NewEnvelope(protocol.TypePairConfirm, protocol.PairConfirmPayload{
				Code:             *pairCode,
				ClientInstanceID: *clientID,
				BrowserType:      *browser,
			})
			_ = sendEnv(confirm)

		case protocol.TypePairConfirm:
			var resp struct {
				OK          bool   `json:"ok"`
				DeviceToken string `json:"deviceToken"`
			}
			_ = env.DecodePayload(&resp)
			if resp.OK && resp.DeviceToken != "" {
				fmt.Fprintf(os.Stdout, "paired! deviceToken=%s\n", resp.DeviceToken)
				_ = sendHello(resp.DeviceToken)
			}

		case protocol.TypeHelloAck:
				var ack protocol.HelloAckPayload
				if err := env.DecodePayload(&ack); err == nil && ack.PairToken != "" {
					fmt.Fprintf(os.Stdout, "paired! deviceToken=%s\n", ack.PairToken)
				}
				fmt.Fprintf(os.Stdout, "connected hello.ack: %s\n", string(env.Payload))

		case protocol.TypePing:
			pong, _ := protocol.NewEnvelope(protocol.TypePong, map[string]any{})
			_ = sendEnv(pong)

		case protocol.TypeTaskExternalRequest:
			var req protocol.TaskExternalRequestPayload
			_ = env.DecodePayload(&req)
			if *autoAcceptExt {
				acc, _ := protocol.NewEnvelope(protocol.TypeTaskExternalAccept, protocol.TaskExternalAcceptPayload{
					TaskID:        req.TaskID,
					WindowID:      1,
					AllowedTabIDs: []int{101},
				})
				_ = sendEnv(acc)
			} else {
				rej, _ := protocol.NewEnvelope(protocol.TypeTaskExternalReject, protocol.TaskExternalRejectPayload{
					TaskID: req.TaskID,
					Reason: "mock rejected external request",
				})
				_ = sendEnv(rej)
			}

		case protocol.TypeApprovalRequest:
			var req protocol.ApprovalRequestPayload
			_ = env.DecodePayload(&req)
			resp, _ := protocol.NewEnvelope(protocol.TypeApprovalRespond, protocol.ApprovalRespondPayload{
				RequestID: req.RequestID,
				TaskID:    req.TaskID,
				Decision:  *approvalDecision,
			})
			_ = sendEnv(resp)

		case protocol.TypeTakeoverRequest:
			var req protocol.TakeoverRequestPayload
			_ = env.DecodePayload(&req)
			resp, _ := protocol.NewEnvelope(protocol.TypeTakeoverResume, protocol.TakeoverResumePayload{
				RequestID: req.RequestID,
				TaskID:    req.TaskID,
			})
			_ = sendEnv(resp)

		case protocol.TypeCommandQueryCache:
			var q protocol.CommandQueryCachePayload
			_ = env.DecodePayload(&q)
			if cached, ok := cmdCache[q.CmdID]; ok {
				resEnv, _ := protocol.NewEnvelope(protocol.TypeCommandResult, cached)
				_ = sendEnv(resEnv)
			} else {
				resEnv, _ := protocol.NewEnvelope(protocol.TypeCommandResult, protocol.CommandResultPayload{
					CmdID:     q.CmdID,
					TaskID:    q.TaskID,
					OK:        false,
					ErrorCode: protocol.ErrUncertainSideEffect,
					ErrorMsg:  "not found in mock cache",
				})
				_ = sendEnv(resEnv)
			}

		case protocol.TypeCommandExec:
			var cmd protocol.CommandExecPayload
			_ = env.DecodePayload(&cmd)
			var resData map[string]any
			switch cmd.Action {
			case protocol.ActionOpenTab:
				nextTabID++
				resData = map[string]any{"tabId": nextTabID, "opened": true}
			case protocol.ActionSnapshot:
				snapSeq++
				resData = map[string]any{
					"snapshotId": fmt.Sprintf("snap_%d", snapSeq),
					"url":        "https://www.douyin.com/user/mrbeast",
					"title":      "MrBeast - 抖音",
					"scrollPct":  18,
					"signals":    map[string]any{"loginWall": false, "captcha": false},
					"elements": []map[string]any{
						{"ref": 12, "tag": "input", "role": "textbox", "text": "搜索你感兴趣的内容", "value": "MrBeast"},
						{"ref": 13, "tag": "button", "role": "button", "text": "搜索"},
						{"ref": 31, "tag": "a", "role": "link", "text": "100人挑战荒岛生存 播放 2.3亿 赞 840万"},
						{"ref": 32, "tag": "a", "role": "link", "text": "我买下了一座游乐园 播放 1.1亿 赞 410万"},
						{"ref": 40, "tag": "button", "role": "button", "text": "确认支付下单", "inForm": true, "isSubmit": true},
					},
				}
			default:
				resData = map[string]any{"action": cmd.Action, "tabId": cmd.TabID, "ok": true}
			}
			rawData, _ := json.Marshal(resData)
			res := protocol.CommandResultPayload{
				CmdID:  cmd.CmdID,
				TaskID: cmd.TaskID,
				OK:     true,
				Data:   rawData,
			}
			cmdCache[cmd.CmdID] = res
			resEnv, _ := protocol.NewEnvelope(protocol.TypeCommandResult, res)
			_ = sendEnv(resEnv)
		}
	}
}
