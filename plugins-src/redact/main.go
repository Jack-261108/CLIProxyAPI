package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef struct {
	void* ptr;
	size_t len;
} cliproxy_buffer;

typedef struct {
	uint32_t abi_version;
	void* host_ctx;
	void* call;
	void* free_buffer;
} cliproxy_host_api;

typedef int (*cliproxy_plugin_call_fn)(char*, uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_plugin_free_fn)(void*, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
	uint32_t abi_version;
	cliproxy_plugin_call_fn call;
	cliproxy_plugin_free_fn free_buffer;
	cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

extern int cliproxyPluginCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void cliproxyPluginFree(void*, size_t);
extern void cliproxyPluginShutdown(void);
*/
import "C"

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"github.com/router-for-me/CLIProxyAPI/v8/plugins-src/redact/redact"
	"github.com/router-for-me/CLIProxyAPI/v8/plugins-src/redact/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/plugins-src/redact/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

type pluginConfig struct {
	Secrets      bool              `json:"secrets" yaml:"secrets"`
	Personal     bool              `json:"personal" yaml:"personal"`
	Kinds        map[string]bool   `json:"kinds" yaml:"kinds"`
	Words        []string          `json:"words" yaml:"words"`
	WordsAnyCase bool              `json:"words_any_case" yaml:"words_any_case"`
	Rules        []redact.Rule     `json:"rules" yaml:"rules"`
	Actions      map[string]string `json:"actions" yaml:"actions"`
	KeyPath      string            `json:"key_path" yaml:"key_path"`
	ConfigPath   string            `json:"config_path" yaml:"config_path"`
}

type lastSawData struct {
	Time     string   `json:"time"`
	Model    string   `json:"model"`
	Count    int      `json:"count"`
	Masked   []string `json:"masked"`
	Original []string `json:"original"`
}

var (
	configMu sync.RWMutex
	cfg      = defaultPluginConfig()

	streamMu sync.Mutex
	streams  = make(map[string][]byte)

	sawMu          sync.RWMutex
	latestSaw      *lastSawData
	statKindsCount = make(map[string]int64)
	statDaysCount  = make(map[string]int64)
	distinctValues = make(map[string]struct{})
)

func defaultPluginConfig() pluginConfig {
	return pluginConfig{
		Secrets:      true,
		Personal:     true,
		Kinds:        map[string]bool{"ssn": true, "passport": true, "iban": true, "birthday": true, "mac": true, "serial": true},
		Words:        []string{},
		WordsAnyCase: false,
		Rules:        []redact.Rule{},
		Actions:      map[string]string{},
		KeyPath:      filepath.Join("auths", "redact.key"),
		ConfigPath:   filepath.Join("auths", "redact-config.json"),
	}
}

func main() {}

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, plugin *C.cliproxy_plugin_api) C.int {
	if plugin == nil {
		return 1
	}
	plugin.abi_version = C.uint32_t(pluginabi.ABIVersion)
	plugin.call = C.cliproxy_plugin_call_fn(C.cliproxyPluginCall)
	plugin.free_buffer = C.cliproxy_plugin_free_fn(C.cliproxyPluginFree)
	plugin.shutdown = C.cliproxy_plugin_shutdown_fn(C.cliproxyPluginShutdown)

	loadPersistedConfig()

	configMu.RLock()
	keyPath := cfg.KeyPath
	configMu.RUnlock()
	if keyPath != "" {
		redact.SetKeyPath(keyPath)
	}
	return 0
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, requestLen C.size_t, response *C.cliproxy_buffer) C.int {
	if response != nil {
		response.ptr = nil
		response.len = 0
	}
	if method == nil {
		writeResponse(response, errorEnvelope("invalid_method", "method is required"))
		return 1
	}
	var reqBytes []byte
	if request != nil && requestLen > 0 {
		reqBytes = C.GoBytes(unsafe.Pointer(request), C.int(requestLen))
	}

	raw, errHandle := handleMethod(C.GoString(method), reqBytes)
	if errHandle != nil {
		writeResponse(response, errorEnvelope("plugin_error", errHandle.Error()))
		return 1
	}
	writeResponse(response, raw)
	return 0
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, len C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {
	streamMu.Lock()
	defer streamMu.Unlock()
	streams = make(map[string][]byte)
}

func handleMethod(method string, request []byte) ([]byte, error) {
	switch method {
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		if errConfigure := configure(request); errConfigure != nil {
			return nil, errConfigure
		}
		return okEnvelope(pluginRegistration())

	case pluginabi.MethodRequestInterceptBefore:
		return interceptRequestBefore(request)

	case pluginabi.MethodRequestInterceptAfter:
		return passThroughRequest(request)

	case pluginabi.MethodResponseInterceptAfter:
		return interceptResponseAfter(request)

	case pluginabi.MethodResponseInterceptStreamChunk:
		return interceptStreamChunk(request)

	case pluginabi.MethodRequestComplete:
		return completeRequest(request)

	case pluginabi.MethodManagementRegister:
		return okEnvelope(pluginapi.ManagementRegistrationResponse{
			Resources: []pluginapi.ResourceRoute{
				{
					Path:        "/ui",
					Menu:        "隐私脱敏",
					Description: "脱敏引擎状态看板、规则管理与在线演练场",
				},
				{
					Path:        "/api/state",
					Description: "获取脱敏引擎状态与统计",
				},
				{
					Path:        "/api/test",
					Description: "演练场测试接口",
				},
				{
					Path:        "/api/config",
					Description: "配置持久化接口",
				},
			},
		})

	case pluginabi.MethodManagementHandle:
		var req pluginapi.ManagementRequest
		if len(request) > 0 {
			_ = json.Unmarshal(request, &req)
		}
		resp, err := handleManagementRequest(req)
		if err != nil {
			return nil, err
		}
		return okEnvelope(resp)

	default:
		return errorEnvelope("unknown_method", "unknown method: "+method), nil
	}
}

func loadPersistedConfig() {
	configMu.Lock()
	defer configMu.Unlock()
	paths := []string{cfg.ConfigPath, "redact-config.json"}
	for _, p := range paths {
		if p == "" {
			continue
		}
		data, err := os.ReadFile(p)
		if err == nil && len(data) > 0 {
			var loaded pluginConfig
			if errUnmarshal := json.Unmarshal(data, &loaded); errUnmarshal == nil {
				cfg.Secrets = loaded.Secrets
				cfg.Personal = loaded.Personal
				cfg.Kinds = loaded.Kinds
				cfg.Words = loaded.Words
				cfg.WordsAnyCase = loaded.WordsAnyCase
				cfg.Rules = loaded.Rules
				cfg.Actions = loaded.Actions
				if loaded.KeyPath != "" {
					cfg.KeyPath = loaded.KeyPath
				}
				return
			}
		}
	}
}

func savePersistedConfig(newCfg pluginConfig) error {
	configMu.Lock()
	cfg.Secrets = newCfg.Secrets
	cfg.Personal = newCfg.Personal
	cfg.Kinds = newCfg.Kinds
	cfg.Words = newCfg.Words
	cfg.WordsAnyCase = newCfg.WordsAnyCase
	cfg.Rules = newCfg.Rules
	cfg.Actions = newCfg.Actions
	if newCfg.KeyPath != "" {
		cfg.KeyPath = newCfg.KeyPath
	}
	savePath := cfg.ConfigPath
	currentCfg := cfg
	configMu.Unlock()

	if savePath != "" {
		_ = os.MkdirAll(filepath.Dir(savePath), 0o755)
		data, errMarshal := json.MarshalIndent(currentCfg, "", "  ")
		if errMarshal != nil {
			return errMarshal
		}
		return os.WriteFile(savePath, data, 0o644)
	}
	return nil
}

func configure(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	var req struct {
		ConfigYAML []byte `json:"config_yaml"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return err
	}
	if len(req.ConfigYAML) == 0 {
		return nil
	}

	newCfg := defaultPluginConfig()
	if err := yaml.Unmarshal(req.ConfigYAML, &newCfg); err != nil {
		return err
	}

	configMu.Lock()
	cfg.Secrets = newCfg.Secrets
	cfg.Personal = newCfg.Personal
	if len(newCfg.Words) > 0 {
		cfg.Words = newCfg.Words
	}
	if newCfg.KeyPath != "" {
		cfg.KeyPath = newCfg.KeyPath
	}
	keyPath := cfg.KeyPath
	configMu.Unlock()

	if keyPath != "" {
		redact.SetKeyPath(keyPath)
	}
	return nil
}

func currentOptions() redact.Options {
	configMu.RLock()
	defer configMu.RUnlock()
	return redact.Options{
		Secrets:      cfg.Secrets,
		Personal:     cfg.Personal,
		Kinds:        cfg.Kinds,
		Words:        cfg.Words,
		WordsAnyCase: cfg.WordsAnyCase,
		Rules:        cfg.Rules,
		Actions:      cfg.Actions,
	}
}

func pluginRegistration() any {
	return map[string]any{
		"schema_version": pluginabi.SchemaVersion,
		"metadata": pluginapi.Metadata{
			Name:             "redact",
			Version:          "1.0.0",
			Author:           "magpie",
			GitHubRepository: "https://github.com/yetone/magpie",
			ConfigFields: []pluginapi.ConfigField{
				{
					Name:        "secrets",
					Type:        pluginapi.ConfigFieldTypeBoolean,
					Description: "Mask API keys, private keys, tokens, and passwords.",
				},
				{
					Name:        "personal",
					Type:        pluginapi.ConfigFieldTypeBoolean,
					Description: "Mask emails, phone numbers, ID cards, and bank cards.",
				},
				{
					Name:        "words",
					Type:        pluginapi.ConfigFieldTypeArray,
					Description: "Custom words to mask.",
				},
				{
					Name:        "key_path",
					Type:        pluginapi.ConfigFieldTypeString,
					Description: "Path to persist the redaction placeholder HMAC key.",
				},
			},
		},
		"capabilities": map[string]bool{
			"request_interceptor":         true,
			"response_interceptor":        true,
			"response_stream_interceptor": true,
			"request_lifecycle_plugin":    true,
			"management_api":              true,
		},
	}
}

func interceptRequestBefore(raw []byte) ([]byte, error) {
	statTotalRequests.Add(1)
	var req pluginapi.RequestInterceptRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	if len(req.Body) == 0 {
		return okEnvelope(pluginapi.RequestInterceptResponse{Headers: req.Headers, Body: req.Body})
	}

	opts := currentOptions()
	var hits []redact.Hit
	var hasBlock bool
	opts.Seen = func(h redact.Hit) {
		hits = append(hits, h)
		if h.Action == redact.Block {
			hasBlock = true
		}
	}

	maskedBody, n := redact.MaskJSON(req.Body, opts)

	if hasBlock {
		statBlockedRequests.Add(1)
		recordLatestSaw(req.Model, n, hits, req.Body, maskedBody)
		return okEnvelope(pluginapi.RequestInterceptResponse{
			Terminate:       true,
			StatusCode:      http.StatusForbidden,
			ResponseHeaders: http.Header{"Content-Type": {"application/json; charset=utf-8"}},
			ResponseBody:    []byte(fmt.Sprintf(`{"error":{"message":"Request held back by Privacy policy: blocked sensitive item detected","type":"policy_error"}}`)),
		})
	}

	if n > 0 || len(hits) > 0 {
		statMaskedRequests.Add(1)
		statMaskedItems.Add(int64(n))
		recordLatestSaw(req.Model, n, hits, req.Body, maskedBody)
		return okEnvelope(pluginapi.RequestInterceptResponse{
			Headers: req.Headers,
			Body:    maskedBody,
		})
	}
	return okEnvelope(pluginapi.RequestInterceptResponse{Headers: req.Headers, Body: req.Body})
}

func passThroughRequest(raw []byte) ([]byte, error) {
	var req pluginapi.RequestInterceptRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	return okEnvelope(pluginapi.RequestInterceptResponse{Headers: req.Headers, Body: req.Body})
}

func recordLatestSaw(model string, count int, hits []redact.Hit, rawBody, maskedBody []byte) {
	sawMu.Lock()
	defer sawMu.Unlock()

	today := time.Now().Format("01-02")
	statDaysCount[today] += int64(count)

	for _, h := range hits {
		if h.Kind != "" {
			statKindsCount[h.Kind]++
		}
		if h.Placeholder != "" {
			distinctValues[h.Placeholder] = struct{}{}
		}
	}

	maskedSnips := extractHumanReadableSnippets(maskedBody)
	origSnips := extractHumanReadableSnippets(rawBody)

	latestSaw = &lastSawData{
		Time:     time.Now().Format("15:04:05"),
		Model:    model,
		Count:    count,
		Masked:   maskedSnips,
		Original: origSnips,
	}
}

// 提取人类可读的对话内容片段，避开繁杂的系统指令和长配置
func extractHumanReadableSnippets(body []byte) []string {
	var payload struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
		Input any `json:"input"`
	}
	_ = json.Unmarshal(body, &payload)

	var lines []string
	if len(payload.Messages) > 0 {
		for i := len(payload.Messages) - 1; i >= 0; i-- {
			m := payload.Messages[i]
			text := stringifyContent(m.Content)
			if text != "" {
				lines = append(lines, fmt.Sprintf("[%s]: %s", m.Role, cleanSnippetText(text)))
				if len(lines) >= 3 {
					break
				}
			}
		}
	}
	if len(lines) == 0 {
		lines = append(lines, cleanSnippetText(string(body)))
	}
	return lines
}

func stringifyContent(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var buf bytes.Buffer
		for _, part := range v {
			if m, ok := part.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					buf.WriteString(t)
				}
			}
		}
		return buf.String()
	}
	return ""
}

func cleanSnippetText(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

func interceptResponseAfter(raw []byte) ([]byte, error) {
	var req pluginapi.ResponseInterceptRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	if len(req.Body) == 0 {
		return okEnvelope(pluginapi.ResponseInterceptResponse{Headers: req.ResponseHeaders, Body: req.Body})
	}

	restored := redact.RestoreJSON(req.Body)
	return okEnvelope(pluginapi.ResponseInterceptResponse{
		Headers: req.ResponseHeaders,
		Body:    restored,
	})
}

func interceptStreamChunk(raw []byte) ([]byte, error) {
	statStreamChunks.Add(1)
	var req pluginapi.StreamChunkInterceptRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	if len(req.Body) == 0 {
		return okEnvelope(pluginapi.StreamChunkInterceptResponse{Headers: req.ResponseHeaders, Body: req.Body})
	}

	streamMu.Lock()
	pending := streams[req.RequestID]
	combined := req.Body
	if len(pending) > 0 {
		combined = append(pending, req.Body...)
		delete(streams, req.RequestID)
	}

	tailLen := findUnclosedPlaceholderTail(combined)
	var emitBytes []byte
	if tailLen > 0 {
		splitAt := len(combined) - tailLen
		streams[req.RequestID] = bytes.Clone(combined[splitAt:])
		emitBytes = combined[:splitAt]
	} else {
		emitBytes = combined
	}
	streamMu.Unlock()

	if len(emitBytes) == 0 {
		return okEnvelope(pluginapi.StreamChunkInterceptResponse{
			Headers: req.ResponseHeaders,
			Body:    []byte{},
		})
	}

	restored := redact.Restore(string(emitBytes), false)
	return okEnvelope(pluginapi.StreamChunkInterceptResponse{
		Headers: req.ResponseHeaders,
		Body:    []byte(restored),
	})
}

func findUnclosedPlaceholderTail(b []byte) int {
	idx := bytes.LastIndex(b, []byte("{{"))
	if idx < 0 {
		return 0
	}
	if bytes.Contains(b[idx:], []byte("}}")) {
		return 0
	}
	tail := len(b) - idx
	if tail > 60 {
		return 0
	}
	return tail
}

func completeRequest(raw []byte) ([]byte, error) {
	var completion pluginapi.RequestCompletion
	if err := json.Unmarshal(raw, &completion); err == nil && completion.RequestID != "" {
		streamMu.Lock()
		delete(streams, completion.RequestID)
		streamMu.Unlock()
	}
	return okEnvelope(map[string]any{"ok": true})
}

func okEnvelope(result any) ([]byte, error) {
	b, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return json.Marshal(pluginabi.Envelope{OK: true, Result: b})
}

func errorEnvelope(code, message string) []byte {
	raw, _ := json.Marshal(pluginabi.Envelope{
		OK:    false,
		Error: pluginabi.NewError(code, message),
	})
	return raw
}

func writeResponse(response *C.cliproxy_buffer, raw []byte) {
	if response == nil || len(raw) == 0 {
		return
	}
	ptr := C.CBytes(raw)
	if ptr == nil {
		return
	}
	response.ptr = ptr
	response.len = C.size_t(len(raw))
}
