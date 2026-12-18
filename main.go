//go:build wasip1

// Package main is the WASM (wasip1) entrypoint for the urMail Telegram Bot plugin.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"

	"github.com/urApps-app/urmail-plugin-telegram-bot/bot"
	plugingo "github.com/urApps-app/urmail/sdk/plugin-go"
)

type sdkPlatform struct{}

func (sdkPlatform) HostAPICall(_ context.Context, req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
	resp, err := plugingo.HostAPICall(plugingo.HostAPICallRequest{
		Method:  req.Method,
		Path:    req.Path,
		Headers: req.Headers,
		BodyB64: req.BodyB64,
	})
	if err != nil {
		return bot.HostAPICallResponse{}, err
	}
	return bot.HostAPICallResponse{
		Status:  resp.Status,
		Headers: resp.Headers,
		BodyB64: resp.BodyB64,
		Error:   resp.Error,
	}, nil
}

func (sdkPlatform) DoHTTPRequest(_ context.Context, req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
	resp, err := plugingo.DoHTTPRequest(plugingo.OutboundHTTPRequest{
		Method:    req.Method,
		URL:       req.URL,
		Headers:   req.Headers,
		BodyB64:   req.BodyB64,
		TimeoutMS: req.TimeoutMS,
	})
	if err != nil {
		return bot.HostHTTPResponse{}, err
	}
	return bot.HostHTTPResponse{
		Status:  resp.Status,
		Headers: resp.Headers,
		BodyB64: resp.BodyB64,
		Error:   resp.Error,
	}, nil
}

func (sdkPlatform) KVGet(_ context.Context, key string) ([]byte, bool, error) {
	resp, err := plugingo.KVGet(key)
	if err != nil {
		return nil, false, err
	}
	if resp.Error != "" {
		return nil, false, errors.New(resp.Error)
	}
	if !resp.Found {
		return nil, false, nil
	}
	raw, err := base64.StdEncoding.DecodeString(resp.ValueB64)
	if err != nil {
		return nil, false, err
	}
	return raw, true, nil
}

func (sdkPlatform) KVPut(_ context.Context, key string, val []byte, ttlSeconds int64) error {
	resp, err := plugingo.KVPut(plugingo.KVPutRequest{
		Key:        key,
		ValueB64:   base64.StdEncoding.EncodeToString(val),
		TTLSeconds: ttlSeconds,
	})
	if err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	return nil
}

func (sdkPlatform) KVCompareAndPut(_ context.Context, key string, value []byte, expected string) (bool, error) {
	return conditionalPut(key, value, expected, 0)
}

func (sdkPlatform) KVClaim(_ context.Context, key string, ttl int64) (bool, error) {
	return conditionalPut(key, []byte("1"), "absent", ttl)
}

func conditionalPut(key string, value []byte, expected string, ttl int64) (bool, error) {
	resp, err := plugingo.KVConditionalPut(plugingo.KVConditionalPutRequest{
		ConditionalKey: key, IfDigest: expected, ValueB64: base64.StdEncoding.EncodeToString(value), TTLSeconds: ttl,
	})
	if err != nil {
		return false, err
	}
	if resp.Error == "KV_CONFLICT" {
		return false, nil
	}
	if resp.Error != "" {
		return false, errors.New(resp.Error)
	}
	return resp.OK, nil
}

func (sdkPlatform) KVDelete(_ context.Context, key string) error {
	resp, err := plugingo.KVDelete(key)
	if err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	return nil
}

func (sdkPlatform) KVList(_ context.Context, prefix string, limit int) ([]string, error) {
	resp, err := plugingo.KVList(plugingo.KVListRequest{
		Prefix: prefix,
		Limit:  limit,
	})
	if err != nil {
		return nil, err
	}
	if resp.Error != "" {
		return nil, errors.New(resp.Error)
	}
	return resp.Keys, nil
}

func (sdkPlatform) Log(level, msg string, fields map[string]any) {
	plugingo.Log(level, msg, fields)
}

func (sdkPlatform) NowUnix() int64 {
	return int64(plugingo.NowUnix())
}

func (sdkPlatform) RandomBytes(n int) []byte {
	if n <= 0 {
		return nil
	}
	return plugingo.RandomBytes(uint64(n))
}

var (
	pluginOnce sync.Once
	pluginApp  *bot.WASMPlugin
	pluginErr  error
)

func getPlugin() (*bot.WASMPlugin, error) {
	pluginOnce.Do(func() {
		pluginApp, pluginErr = bot.NewWASMPlugin(sdkPlatform{})
	})
	return pluginApp, pluginErr
}

//go:wasmexport handle_http
func handleHTTP() (rc int32) {
	defer func() {
		if r := recover(); r != nil {
			rc = plugingo.OutputJSON(plugingo.HTTPResponse{Status: 500})
		}
	}()
	var req bot.PluginHTTPRequest
	if err := plugingo.InputJSON(&req); err != nil {
		return plugingo.OutputJSON(plugingo.HTTPResponse{Status: 400})
	}
	app, err := getPlugin()
	if err != nil {
		return plugingo.OutputJSON(plugingo.HTTPResponse{Status: 500})
	}
	resp := app.HandleHTTP(context.Background(), req)
	return plugingo.OutputJSON(plugingo.HTTPResponse{
		Status:  resp.Status,
		Headers: resp.Headers,
		BodyB64: resp.BodyB64,
	})
}

//go:wasmexport on_event
func onEvent() (rc int32) {
	defer func() {
		if r := recover(); r != nil {
			rc = plugingo.OutputJSON(plugingo.EventResponse{OK: false, Error: "panic"})
		}
	}()
	var env bot.PluginEventEnvelope
	if err := plugingo.InputJSON(&env); err != nil {
		return plugingo.OutputJSON(plugingo.EventResponse{OK: false, Error: err.Error()})
	}
	app, err := getPlugin()
	if err != nil {
		return plugingo.OutputJSON(plugingo.EventResponse{OK: false, Error: err.Error()})
	}
	if err := app.OnEvent(context.Background(), env); err != nil {
		return plugingo.OutputJSON(plugingo.EventResponse{OK: false, Error: err.Error()})
	}
	return plugingo.OutputJSON(plugingo.EventResponse{OK: true})
}

//go:wasmexport on_notify
func onNotify() (rc int32) {
	defer func() {
		if r := recover(); r != nil {
			rc = plugingo.OutputJSON(plugingo.StatusResponse{OK: false, Error: "panic"})
		}
	}()
	var req struct {
		Contract  string                   `json:"contract"`
		ID        string                   `json:"id"`
		Operation string                   `json:"operation"`
		RequestID string                   `json:"request_id"`
		MailboxID int64                    `json:"mailbox_id"`
		Payload   bot.NotificationDelivery `json:"payload"`
	}
	if plugingo.InputJSON(&req) != nil || req.Contract != "notification.channel@1" || req.ID != "telegram" || req.Operation != "deliver" {
		return plugingo.OutputJSON(plugingo.StatusResponse{Error: "INVALID_NOTIFICATION_REQUEST"})
	}
	app, err := getPlugin()
	if err != nil {
		return plugingo.OutputJSON(plugingo.StatusResponse{Error: "NOTIFICATION_UNAVAILABLE"})
	}
	if err := app.DeliverNotification(context.Background(), req.MailboxID, req.RequestID, req.Payload); err != nil {
		return plugingo.OutputJSON(plugingo.StatusResponse{Error: "NOTIFICATION_DELIVERY_FAILED"})
	}
	return plugingo.OutputJSON(plugingo.StatusResponse{OK: true})
}

//go:wasmexport on_tick
func onTick() (rc int32) {
	defer func() {
		if r := recover(); r != nil {
			rc = plugingo.OutputJSON(plugingo.TickResponse{OK: false, Error: "panic"})
		}
	}()
	var req bot.PluginTickRequest
	if err := plugingo.InputJSON(&req); err != nil {
		return plugingo.OutputJSON(plugingo.TickResponse{OK: false, Error: err.Error()})
	}
	app, err := getPlugin()
	if err != nil {
		return plugingo.OutputJSON(plugingo.TickResponse{OK: false, Error: err.Error()})
	}
	if err := app.OnTick(context.Background(), req); err != nil {
		return plugingo.OutputJSON(plugingo.TickResponse{OK: false, Error: err.Error()})
	}
	return plugingo.OutputJSON(plugingo.TickResponse{OK: true})
}

//go:wasmexport on_action
func onAction() (rc int32) {
	defer func() {
		if r := recover(); r != nil {
			rc = plugingo.OutputJSON(plugingo.ActionResponse{OK: false, Error: "panic"})
		}
	}()
	var req bot.PluginActionRequest
	if err := plugingo.InputJSON(&req); err != nil {
		return plugingo.OutputJSON(plugingo.ActionResponse{OK: false, Error: err.Error()})
	}
	app, err := getPlugin()
	if err != nil {
		return plugingo.OutputJSON(plugingo.ActionResponse{OK: false, Error: err.Error()})
	}
	resp := app.OnAction(context.Background(), req)
	return plugingo.OutputJSON(plugingo.ActionResponse{
		OK:         resp.OK,
		MessageKey: resp.MessageKey,
		Data:       resp.Data,
		Error:      resp.Error,
	})
}

//go:wasmexport on_config_changed
func onConfigChanged() (rc int32) {
	defer func() {
		if r := recover(); r != nil {
			rc = plugingo.OutputJSON(plugingo.StatusResponse{OK: false, Error: "panic"})
		}
	}()
	raw := plugingo.InputBytes()
	app, err := getPlugin()
	if err != nil {
		return plugingo.OutputJSON(plugingo.StatusResponse{OK: false, Error: err.Error()})
	}
	if len(raw) > 0 {
		// Validate JSON before saving.
		var check map[string]any
		if err := json.Unmarshal(raw, &check); err != nil {
			return plugingo.OutputJSON(plugingo.StatusResponse{OK: false, Error: err.Error()})
		}
	}
	if err := app.OnConfigChanged(context.Background(), raw); err != nil {
		return plugingo.OutputJSON(plugingo.StatusResponse{OK: false, Error: err.Error()})
	}
	return plugingo.OutputJSON(plugingo.StatusResponse{OK: true})
}

//go:wasmexport on_activate
func onActivate() (rc int32) {
	return handleLifecycle(func(ctx context.Context, app *bot.WASMPlugin, req bot.PluginLifecycleRequest) error {
		return app.OnActivate(ctx, req)
	})
}

//go:wasmexport on_deactivate
func onDeactivate() (rc int32) {
	return handleLifecycle(func(ctx context.Context, app *bot.WASMPlugin, req bot.PluginLifecycleRequest) error {
		return app.OnDeactivate(ctx, req)
	})
}

//go:wasmexport on_uninstall
func onUninstall() (rc int32) {
	return handleLifecycle(func(ctx context.Context, app *bot.WASMPlugin, req bot.PluginLifecycleRequest) error {
		return app.OnUninstall(ctx, req)
	})
}

func handleLifecycle(fn func(context.Context, *bot.WASMPlugin, bot.PluginLifecycleRequest) error) (rc int32) {
	defer func() {
		if r := recover(); r != nil {
			rc = plugingo.OutputJSON(bot.PluginLifecycleResponse{OK: false, Error: "panic"})
		}
	}()
	var req bot.PluginLifecycleRequest
	raw := plugingo.InputBytes()
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return plugingo.OutputJSON(bot.PluginLifecycleResponse{OK: false, Error: err.Error()})
		}
	}
	app, err := getPlugin()
	if err != nil {
		return plugingo.OutputJSON(bot.PluginLifecycleResponse{OK: false, Error: err.Error()})
	}
	if err := fn(context.Background(), app, req); err != nil {
		return plugingo.OutputJSON(bot.PluginLifecycleResponse{OK: false, Error: err.Error()})
	}
	return plugingo.OutputJSON(bot.PluginLifecycleResponse{OK: true})
}

func main() {}
