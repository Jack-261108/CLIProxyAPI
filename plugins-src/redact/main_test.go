package main

import (
	"encoding/json"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/plugins-src/redact/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/plugins-src/redact/sdk/pluginapi"
)

func TestRedactPluginRegister(t *testing.T) {
	respBytes, err := handleMethod(pluginabi.MethodPluginRegister, nil)
	if err != nil {
		t.Fatalf("handleMethod register error: %v", err)
	}

	var env pluginabi.Envelope
	if err := json.Unmarshal(respBytes, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if !env.OK {
		t.Fatalf("expected OK = true, got error: %v", env.Error)
	}
}

func TestRedactRequestAndResponseCycle(t *testing.T) {
	secretKey := "sk-1234567890abcdef1234567890abcdef"
	rawJSON := []byte(`{"model":"gpt-4","messages":[{"role":"user","content":"my secret key is ` + secretKey + `"}]}`)

	reqPayload, _ := json.Marshal(pluginapi.RequestInterceptRequest{
		RequestID: "req-1",
		Body:      rawJSON,
	})

	// 1. 请求脱敏
	interceptResp, err := handleMethod(pluginabi.MethodRequestInterceptBefore, reqPayload)
	if err != nil {
		t.Fatalf("intercept before error: %v", err)
	}

	var env pluginabi.Envelope
	if err := json.Unmarshal(interceptResp, &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var reqResp pluginapi.RequestInterceptResponse
	if err := json.Unmarshal(env.Result, &reqResp); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}

	maskedBodyStr := string(reqResp.Body)
	if string(reqResp.Body) == string(rawJSON) {
		t.Fatalf("expected body to be masked, got original")
	}
	if !testing.Short() && string(reqResp.Body) == "" {
		t.Fatalf("masked body is empty")
	}

	// 2. 模拟 LLM 原样或引用返回占位符内容
	simulatedLLMResponse, _ := json.Marshal(map[string]any{
		"choices": []map[string]any{
			{
				"message": map[string]any{
					"content": "Received: " + maskedBodyStr,
				},
			},
		},
	})
	respPayload, _ := json.Marshal(pluginapi.ResponseInterceptRequest{
		RequestID: "req-1",
		Body:      simulatedLLMResponse,
	})

	respIntercept, err := handleMethod(pluginabi.MethodResponseInterceptAfter, respPayload)
	if err != nil {
		t.Fatalf("intercept after error: %v", err)
	}
	var respEnv pluginabi.Envelope
	if err := json.Unmarshal(respIntercept, &respEnv); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var resResult pluginapi.ResponseInterceptResponse
	if err := json.Unmarshal(respEnv.Result, &resResult); err != nil {
		t.Fatalf("unmarshal resp: %v", err)
	}

	restoredStr := string(resResult.Body)
	if !testing.Short() && !json.Valid(resResult.Body) {
		t.Fatalf("restored body is not valid JSON")
	}
	// 验证密钥已被还原
	if !containsSubstring(restoredStr, secretKey) {
		t.Fatalf("expected restored body to contain secretKey %q, got: %s", secretKey, restoredStr)
	}
}

func TestRedactStreamChunkCycle(t *testing.T) {
	token := "sk-ant-api03-abcdef1234567890abcdef1234567890"
	rawJSON := []byte(`{"model":"gpt-4","messages":[{"role":"user","content":"auth: ` + token + `"}]}`)

	// 请求脱敏
	reqPayload, _ := json.Marshal(pluginapi.RequestInterceptRequest{
		RequestID: "stream-req-1",
		Body:      rawJSON,
	})
	interceptResp, err := handleMethod(pluginabi.MethodRequestInterceptBefore, reqPayload)
	if err != nil {
		t.Fatalf("intercept before error: %v", err)
	}
	var env pluginabi.Envelope
	_ = json.Unmarshal(interceptResp, &env)
	var reqResp pluginapi.RequestInterceptResponse
	_ = json.Unmarshal(env.Result, &reqResp)

	maskedBody := string(reqResp.Body)
	if !containsSubstring(maskedBody, "{{") {
		t.Fatalf("expected placeholder in masked body: %s", maskedBody)
	}

	// 模拟 SSE 流返回
	chunkPayload, _ := json.Marshal(pluginapi.StreamChunkInterceptRequest{
		RequestID: "stream-req-1",
		Body:      []byte(`data: {"choices":[{"delta":{"content":"token is ` + maskedBody + `"}}]}\n\n`),
	})
	chunkResp, err := handleMethod(pluginabi.MethodResponseInterceptStreamChunk, chunkPayload)
	if err != nil {
		t.Fatalf("intercept stream chunk error: %v", err)
	}
	var chunkEnv pluginabi.Envelope
	_ = json.Unmarshal(chunkResp, &chunkEnv)
	var chunkResult pluginapi.StreamChunkInterceptResponse
	_ = json.Unmarshal(chunkEnv.Result, &chunkResult)

	if !containsSubstring(string(chunkResult.Body), token) {
		t.Fatalf("expected restored token in stream chunk, got: %s", string(chunkResult.Body))
	}

	// 模拟请求完成
	compPayload, _ := json.Marshal(pluginapi.RequestCompletion{
		RequestID: "stream-req-1",
	})
	_, _ = handleMethod(pluginabi.MethodRequestComplete, compPayload)
}

func TestManagementUIAndAPIs(t *testing.T) {
	// 1. 测试 management.register
	regBytes, err := handleMethod(pluginabi.MethodManagementRegister, nil)
	if err != nil {
		t.Fatalf("management.register failed: %v", err)
	}
	var regEnv pluginabi.Envelope
	if err := json.Unmarshal(regBytes, &regEnv); err != nil || !regEnv.OK {
		t.Fatalf("management.register not ok: %v", err)
	}

	// 2. 测试获取 UI 页面
	uiReq, _ := json.Marshal(pluginapi.ManagementRequest{Path: "/ui"})
	uiBytes, err := handleMethod(pluginabi.MethodManagementHandle, uiReq)
	if err != nil {
		t.Fatalf("management.handle /ui failed: %v", err)
	}
	var uiEnv pluginabi.Envelope
	_ = json.Unmarshal(uiBytes, &uiEnv)
	var uiResp pluginapi.ManagementResponse
	_ = json.Unmarshal(uiEnv.Result, &uiResp)
	if !containsSubstring(string(uiResp.Body), "隐私与脱敏") {
		t.Fatalf("expected UI HTML to contain title, got: %s", string(uiResp.Body))
	}
	if !containsSubstring(string(uiResp.Body), "没让厂商看到的") {
		t.Fatalf("expected UI HTML to contain hero card, got: %s", string(uiResp.Body))
	}

	// 3. 测试获取 state 接口 /api/state
	stateReq, _ := json.Marshal(pluginapi.ManagementRequest{Path: "/api/state"})
	stateBytes, err := handleMethod(pluginabi.MethodManagementHandle, stateReq)
	if err != nil {
		t.Fatalf("management.handle /api/state failed: %v", err)
	}
	var stateEnv pluginabi.Envelope
	_ = json.Unmarshal(stateBytes, &stateEnv)
	var stateResp pluginapi.ManagementResponse
	_ = json.Unmarshal(stateEnv.Result, &stateResp)
	if !containsSubstring(string(stateResp.Body), "uptime_seconds") {
		t.Fatalf("expected state response to contain uptime_seconds, got: %s", string(stateResp.Body))
	}

	// 4. 测试在线脱敏测试接口 /redact/api/test
	testBody, _ := json.Marshal(map[string]string{
		"text": "测试密钥: sk-ant-api03-abcdef1234567890abcdef1234567890",
	})
	testReq, _ := json.Marshal(pluginapi.ManagementRequest{
		Path: "/redact/api/test",
		Body: testBody,
	})
	testBytes, err := handleMethod(pluginabi.MethodManagementHandle, testReq)
	if err != nil {
		t.Fatalf("management.handle /redact/api/test failed: %v", err)
	}
	var testEnv pluginabi.Envelope
	_ = json.Unmarshal(testBytes, &testEnv)
	var testResp pluginapi.ManagementResponse
	_ = json.Unmarshal(testEnv.Result, &testResp)
	if !containsSubstring(string(testResp.Body), "{{") {
		t.Fatalf("expected test response to contain masked placeholder: %s", string(testResp.Body))
	}

	// 5. 测试保存配置接口 /redact/api/config
	cfgBody, _ := json.Marshal(pluginConfig{
		Secrets:  true,
		Personal: true,
		Words:    []string{"corp-internal-project"},
	})
	cfgReq, _ := json.Marshal(pluginapi.ManagementRequest{
		Method: "POST",
		Path:   "/redact/api/config",
		Body:   cfgBody,
	})
	cfgRespBytes, err := handleMethod(pluginabi.MethodManagementHandle, cfgReq)
	if err != nil {
		t.Fatalf("management.handle /redact/api/config failed: %v", err)
	}
	var cfgEnv pluginabi.Envelope
	_ = json.Unmarshal(cfgRespBytes, &cfgEnv)
	var cfgResp pluginapi.ManagementResponse
	_ = json.Unmarshal(cfgEnv.Result, &cfgResp)
	if !containsSubstring(string(cfgResp.Body), "corp-internal-project") {
		t.Fatalf("expected updated config to contain custom word, got: %s", string(cfgResp.Body))
	}
}

func containsSubstring(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || (len(s) > 0 && len(sub) > 0 && stringContains(s, sub)))
}

func stringContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
