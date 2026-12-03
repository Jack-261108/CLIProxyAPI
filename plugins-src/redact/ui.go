package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/plugins-src/redact/redact"
	"github.com/router-for-me/CLIProxyAPI/v8/plugins-src/redact/sdk/pluginapi"
)

var (
	statTotalRequests   atomic.Int64
	statMaskedRequests  atomic.Int64
	statMaskedItems     atomic.Int64
	statStreamChunks    atomic.Int64
	statBlockedRequests atomic.Int64
	statStartTime       = time.Now()
)

func handleManagementRequest(req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	path := strings.TrimSpace(req.Path)
	queryAction := ""
	if req.Query != nil {
		queryAction = req.Query.Get("action")
	}

	switch {
	case strings.HasSuffix(path, "/api/state") || queryAction == "state":
		return handleAPIState()
	case strings.HasSuffix(path, "/api/config") || queryAction == "config":
		if strings.EqualFold(req.Method, http.MethodPost) && len(req.Body) > 0 {
			return handleAPISaveConfig(req.Body)
		}
		if req.Query != nil && req.Query.Get("save") != "" {
			return handleAPISaveConfig([]byte(req.Query.Get("save")))
		}
		return handleAPIState()
	case strings.HasSuffix(path, "/api/test") || queryAction == "test":
		queryText := ""
		if req.Query != nil {
			queryText = req.Query.Get("text")
		}
		return handleAPITest(queryText, req.Body)
	default:
		headers := make(http.Header)
		headers.Set("Content-Type", "text/html; charset=utf-8")
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusOK,
			Headers:    headers,
			Body:       []byte(uiHTML),
		}, nil
	}
}

func handleAPIState() (pluginapi.ManagementResponse, error) {
	configMu.RLock()
	currentCfg := cfg
	configMu.RUnlock()

	sawMu.RLock()
	var lastSawCopy *lastSawData
	if latestSaw != nil {
		c := *latestSaw
		lastSawCopy = &c
	}
	kindsCount := make(map[string]int64, len(statKindsCount))
	for k, v := range statKindsCount {
		kindsCount[k] = v
	}
	daysCount := make(map[string]int64, len(statDaysCount))
	for k, v := range statDaysCount {
		daysCount[k] = v
	}
	distinctCount := len(distinctValues)
	sawMu.RUnlock()

	state := map[string]any{
		"uptime_seconds":   int(time.Since(statStartTime).Seconds()),
		"total_requests":   statTotalRequests.Load(),
		"masked_requests":  statMaskedRequests.Load(),
		"masked_items":     statMaskedItems.Load(),
		"stream_chunks":    statStreamChunks.Load(),
		"blocked_requests": statBlockedRequests.Load(),
		"distinct_values":  distinctCount,
		"kinds_count":      kindsCount,
		"days_count":       daysCount,
		"config":           currentCfg,
		"latest_saw":       lastSawCopy,
	}

	b, _ := json.Marshal(state)
	headers := make(http.Header)
	headers.Set("Content-Type", "application/json; charset=utf-8")
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK,
		Headers:    headers,
		Body:       b,
	}, nil
}

func handleAPISaveConfig(body []byte) (pluginapi.ManagementResponse, error) {
	var newCfg pluginConfig
	if err := json.Unmarshal(body, &newCfg); err != nil {
		headers := make(http.Header)
		headers.Set("Content-Type", "application/json; charset=utf-8")
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusBadRequest,
			Headers:    headers,
			Body:       []byte(`{"error":"invalid config json"}`),
		}, nil
	}

	if errSave := savePersistedConfig(newCfg); errSave != nil {
		headers := make(http.Header)
		headers.Set("Content-Type", "application/json; charset=utf-8")
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusInternalServerError,
			Headers:    headers,
			Body:       []byte(`{"error":"failed to save config"}`),
		}, nil
	}

	return handleAPIState()
}

type testRequestPayload struct {
	Text string `json:"text"`
}

type testResponsePayload struct {
	Original string       `json:"original"`
	Masked   string       `json:"masked"`
	Restored string       `json:"restored"`
	Items    int          `json:"items"`
	Hits     []redact.Hit `json:"hits"`
	Elapsed  string       `json:"elapsed"`
}

func handleAPITest(queryText string, body []byte) (pluginapi.ManagementResponse, error) {
	text := queryText
	if text == "" && len(body) > 0 {
		var in testRequestPayload
		_ = json.Unmarshal(body, &in)
		text = in.Text
	}
	if text == "" {
		text = `const apiKey = "sk-ant-api03-abcdef1234567890abcdef1234567890";
// 数据库连接串
const dbUri = "postgres://root:AdminPassword123@192.168.1.100:5432/main";
// 客户联系电话与邮箱
const phone = "13800138000";
const email = "user@example.com";`
	}

	opts := currentOptions()
	var hits []redact.Hit
	opts.Seen = func(h redact.Hit) {
		hits = append(hits, h)
	}

	start := time.Now()
	masked, n := redact.Mask(text, opts)
	restored := redact.Restore(masked, false)
	elapsed := time.Since(start)

	resp := testResponsePayload{
		Original: text,
		Masked:   masked,
		Restored: restored,
		Items:    n,
		Hits:     hits,
		Elapsed:  elapsed.String(),
	}

	b, _ := json.Marshal(resp)
	headers := make(http.Header)
	headers.Set("Content-Type", "application/json; charset=utf-8")
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK,
		Headers:    headers,
		Body:       b,
	}, nil
}

const uiHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0">
  <title>CLIProxyAPI - 隐私与脱敏中心</title>
  <style>
    :root {
      --bg: #1c1c20;
      --card: #242429;
      --card-2: #202025;
      --pill: #2d2d33;
      --pill-hover: #36363d;
      --seg-track: rgba(255, 255, 255, 0.04);
      --seg-thumb: rgba(255, 255, 255, 0.14);
      --line: #323238;
      --line-2: #2a2a30;
      --fg: #ededf0;
      --fg-2: #a2a2aa;
      --muted: #73737c;
      --faint: #52525a;
      --accent: #6366f1;
      --accent-soft: rgba(99, 102, 241, 0.15);
      --green: #10b981;
      --green-soft: rgba(16, 185, 129, 0.15);
      --red: #ef4444;
      --red-soft: rgba(239, 68, 68, 0.15);
      --amber: #f59e0b;
      --amber-soft: rgba(245, 158, 11, 0.15);
      --font: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", Roboto, system-ui, sans-serif;
      --code: ui-monospace, "SF Mono", Menlo, Consolas, monospace;
    }
    * { box-sizing: border-box; margin: 0; padding: 0; }
    body {
      font-family: var(--font);
      background-color: var(--bg);
      color: var(--fg);
      padding: 36px 20px 80px;
      line-height: 1.5;
      -webkit-font-smoothing: antialiased;
    }
    .container { max-width: 860px; margin: 0 auto; }

    header {
      display: flex;
      justify-content: space-between;
      align-items: baseline;
      margin-bottom: 24px;
    }
    .brand-title {
      font-size: 21px;
      font-weight: 600;
      letter-spacing: -.02em;
      color: var(--fg);
    }
    .brand-sub {
      font-size: 13px;
      color: var(--muted);
      margin-top: 3px;
    }

    /* 顶部卡片：magpie 极简沉静设计 */
    .mask-obs {
      position: relative;
      margin-bottom: 24px;
      padding: 24px 28px 20px;
      border-radius: 12px;
      border: 1px solid var(--line);
      background: var(--card);
    }
    .mo-name { font-size: 11px; letter-spacing: .12em; text-transform: uppercase; color: var(--fg-2); font-weight: 600; }
    .mo-sub { margin-top: 5px; font-size: 12.5px; color: var(--muted); }
    .mo-hero {
      display: grid;
      grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
      gap: 32px;
      align-items: center;
      margin-top: 22px;
    }
    .mo-num {
      font-family: "SF Pro Display", var(--font);
      font-size: 54px;
      font-weight: 200;
      line-height: 1;
      letter-spacing: -.04em;
      color: var(--fg);
      font-variant-numeric: tabular-nums;
    }
    .mo-unit { margin-top: 10px; font-size: 12.5px; color: var(--fg-2); }
    .mo-stats { border-top: 1px solid var(--line); padding-top: 3px; }
    .mo-stat {
      display: flex;
      justify-content: space-between;
      align-items: baseline;
      padding: 6px 0;
      border-bottom: 1px solid var(--line-2);
      font-size: 12.5px;
      color: var(--muted);
    }
    .mo-stat b {
      font-size: 14px;
      font-weight: 500;
      color: var(--fg);
      font-variant-numeric: tabular-nums;
    }

    /* 最新请求展示卡片 (仿 magpie maskSawPane) */
    .mo-saw {
      margin-bottom: 24px;
      border-radius: 12px;
      background: var(--card-2);
      border: 1px solid var(--line);
      overflow: hidden;
    }
    .mo-saw-head {
      display: flex;
      align-items: center;
      justify-content: space-between;
      padding: 10px 16px;
      border-bottom: 1px solid var(--line);
      background: var(--card);
    }
    .mo-saw-title {
      display: flex;
      align-items: baseline;
      gap: 8px;
      font-size: 12px;
    }
    .mo-saw-title .label {
      font-weight: 600;
      letter-spacing: .08em;
      text-transform: uppercase;
      color: var(--fg);
    }
    .mo-saw-title .hint {
      color: var(--muted);
    }
    .mo-saw-body {
      padding: 14px 18px;
      font-family: var(--code);
      font-size: 12.5px;
      line-height: 1.8;
      color: var(--fg-2);
      word-break: break-all;
      white-space: pre-wrap;
    }
    .mo-ph {
      display: inline-block;
      padding: 1px 6px;
      margin: 0 2px;
      border-radius: 5px;
      font-family: var(--code);
      font-size: 11.5px;
      font-weight: 500;
      color: var(--accent);
      background: var(--accent-soft);
      border: 1px solid rgba(99, 102, 241, 0.3);
    }

    /* 分组标题与列表：magpie row-head 与 list prefs */
    .row-head {
      display: flex;
      align-items: center;
      justify-content: space-between;
      margin: 28px 0 10px;
      padding: 0 2px;
    }
    .row-head .label {
      font-size: 11px;
      font-weight: 600;
      letter-spacing: .08em;
      text-transform: uppercase;
      color: var(--muted);
    }
    .list.prefs {
      border: 1px solid var(--line);
      border-radius: 12px;
      background: var(--card);
      overflow: hidden;
    }
    .row.pref {
      display: flex;
      align-items: center;
      justify-content: space-between;
      padding: 12px 18px;
      min-height: 48px;
      gap: 16px;
    }
    .row.pref + .row.pref { border-top: 1px solid var(--line-2); }
    .row.pref .who { flex: 1 1 auto; min-width: 0; }
    .row.pref .name { font-size: 13.5px; font-weight: 500; color: var(--fg); }
    .row.pref .sub { font-size: 12px; color: var(--muted); margin-top: 2px; }
    .row.pref .val { flex: none; display: flex; align-items: center; gap: 8px; }

    /* 胶囊选择器：magpie .segs */
    .segs {
      position: relative;
      display: inline-flex;
      padding: 2px;
      border-radius: 7px;
      background: var(--pill);
    }
    .opt {
      border: 0;
      background: none;
      font: inherit;
      cursor: pointer;
      position: relative;
      z-index: 1;
      height: 23px;
      padding: 0 10px;
      border-radius: 5px;
      font-size: 12px;
      color: var(--muted);
      transition: color .15s, background .15s;
    }
    .opt:hover:not(.on) { color: var(--fg-2); }
    .opt.on {
      color: var(--fg);
      background: var(--seg-thumb);
      font-weight: 500;
      box-shadow: 0 1px 2px rgba(0, 0, 0, .2);
    }
    .opt.on.block { color: var(--red); background: var(--red-soft); }
    .opt.on.warn { color: var(--amber); background: var(--amber-soft); }
    .opt.on.mask { color: var(--accent); background: var(--accent-soft); }

    /* 输入框与按钮 */
    input.words {
      background: var(--card-2);
      border: 1px solid var(--line);
      border-radius: 6px;
      padding: 5px 10px;
      color: var(--fg);
      font-size: 12.5px;
      outline: none;
      width: 250px;
      font-family: inherit;
    }
    input.words:focus { border-color: var(--accent); }
    .btn-text {
      background: none;
      border: none;
      color: var(--accent);
      font-size: 12px;
      font-weight: 500;
      cursor: pointer;
      padding: 3px 7px;
      border-radius: 4px;
    }
    .btn-text:hover { background: var(--pill); }
    .btn-text.danger { color: var(--red); }

    .rule-item {
      display: flex;
      align-items: center;
      justify-content: space-between;
      padding: 9px 18px;
      border-top: 1px solid var(--line-2);
      background: var(--card-2);
      font-size: 12.5px;
    }
    .rule-badge {
      display: inline-block;
      font-family: var(--code);
      font-size: 11px;
      padding: 1px 6px;
      border-radius: 4px;
      background: var(--pill);
      color: var(--fg-2);
      margin-right: 8px;
    }

    /* 演练场 */
    .playground-box { padding: 16px 18px; }
    .playground-box textarea {
      width: 100%;
      height: 90px;
      background: var(--card-2);
      border: 1px solid var(--line);
      border-radius: 8px;
      color: var(--fg);
      padding: 10px 12px;
      font-family: var(--code);
      font-size: 12px;
      resize: vertical;
      outline: none;
      margin-bottom: 10px;
    }
    .playground-box textarea:focus { border-color: var(--accent); }
    .primary-btn {
      background: var(--accent);
      color: #fff;
      border: 0;
      padding: 6px 14px;
      border-radius: 6px;
      font-size: 12.5px;
      font-weight: 500;
      cursor: pointer;
    }
    .primary-btn:hover { opacity: .9; }

    .test-result-panel {
      margin-top: 14px;
      border-radius: 8px;
      background: var(--card-2);
      border: 1px solid var(--line);
      padding: 12px 14px;
      font-size: 12px;
      font-family: var(--code);
    }
    .test-sec-title {
      font-size: 11px;
      font-weight: 600;
      text-transform: uppercase;
      letter-spacing: .05em;
      color: var(--muted);
      margin-bottom: 4px;
    }

    .toast {
      position: fixed;
      bottom: 24px;
      right: 24px;
      background: var(--card);
      border: 1px solid var(--line);
      color: var(--fg);
      padding: 7px 15px;
      border-radius: 7px;
      font-size: 12.5px;
      box-shadow: 0 4px 12px rgba(0,0,0,0.3);
      opacity: 0;
      transition: opacity .2s;
      pointer-events: none;
    }
    .toast.show { opacity: 1; }
  </style>
</head>
<body>
  <div class="container">
    <header>
      <div>
        <div class="brand-title">隐私与脱敏</div>
        <div class="brand-sub">敏感信息离开本机前自动遮盖，模型回复自动无缝还原</div>
      </div>
      <div class="segs">
        <span class="opt on">运行中</span>
      </div>
    </header>

    <!-- 顶部概览大卡片 (magpie mask-obs) -->
    <div class="mask-obs">
      <div class="mo-head">
        <div>
          <div class="mo-name">没让厂商看到的</div>
          <div class="mo-sub">保护 API 密钥、密码、Token、手机号等核心数据不被模型采集</div>
        </div>
      </div>
      <div class="mo-hero">
        <div>
          <div class="mo-num" id="stat-items">0</div>
          <div class="mo-unit">已脱敏保护的数据总量 (values masked)</div>
        </div>
        <div class="mo-stats">
          <div class="mo-stat"><span>不同敏感项 (Distinct)</span><b id="stat-distinct">0</b></div>
          <div class="mo-stat"><span>保护请求数 (Requests)</span><b id="stat-requests">0</b></div>
          <div class="mo-stat"><span>安全阻断数 (Held back)</span><b id="stat-blocked" style="color: var(--red);">0</b></div>
          <div class="mo-stat"><span>流式 Chunk (Tokens)</span><b id="stat-chunks">0</b></div>
        </div>
      </div>
    </div>

    <!-- 最新请求展示卡片 (magpie maskSawPane，替代原先密密麻麻的标签云) -->
    <div class="mo-saw" id="saw-container" style="display: none;">
      <div class="mo-saw-head">
        <div class="mo-saw-title">
          <span class="label">最近一次受保护的请求</span>
          <span class="hint" id="saw-hint"></span>
        </div>
        <div class="segs">
          <button class="opt on" id="btn-saw-masked" onclick="toggleSawMode(true)">厂商看到的</button>
          <button class="opt" id="btn-saw-orig" onclick="toggleSawMode(false)">原始明文</button>
        </div>
      </div>
      <div class="mo-saw-body" id="saw-body"></div>
    </div>

    <!-- 想要遮盖的内容 (What to mask) -->
    <div class="row-head">
      <span class="label">想要遮盖的内容</span>
    </div>
    <div class="list prefs">
      <div class="row pref">
        <div class="who">
          <div class="name">遮盖密码与密钥 (Mask secrets)</div>
          <div class="sub">API 密钥、私钥、Token、数据库连接密码以占位符发往模型，并自动在回答中还原</div>
        </div>
        <div class="val">
          <div class="segs">
            <button class="opt" id="btn-secrets-off" onclick="setPref('secrets', false)">关</button>
            <button class="opt on" id="btn-secrets-on" onclick="setPref('secrets', true)">开</button>
          </div>
        </div>
      </div>

      <div class="row pref">
        <div class="who">
          <div class="name">遮盖个人信息 (Mask personal data)</div>
          <div class="sub">电子邮箱、手机号码、身份证号、银行卡号等个人敏感数据</div>
        </div>
        <div class="val">
          <div class="segs">
            <button class="opt" id="btn-personal-off" onclick="setPref('personal', false)">关</button>
            <button class="opt on" id="btn-personal-on" onclick="setPref('personal', true)">开</button>
          </div>
        </div>
      </div>

      <div class="row pref" id="row-kinds" style="display: flex; flex-direction: column; align-items: stretch; background: var(--card-2);">
        <div style="font-size: 11px; font-weight: 600; color: var(--muted); margin-bottom: 8px; text-transform: uppercase;">细项控制 (Personal items)</div>
        <div id="kinds-list" style="display: grid; grid-template-columns: repeat(auto-fit, minmax(230px, 1fr)); gap: 8px;"></div>
      </div>

      <div class="row pref">
        <div class="who">
          <div class="name">自定义敏感词 (Masked words)</div>
          <div class="sub">需要向模型隐藏的项目代号、主机名、私有名称，多个以逗号隔开</div>
        </div>
        <div class="val">
          <input type="text" class="words" id="input-words" placeholder="例如: project_x, host.internal" onchange="saveWords()">
        </div>
      </div>

      <div class="row pref">
        <div class="who">
          <div class="name">敏感词任意大小写匹配 (Any case)</div>
          <div class="sub">例如填写的敏感词为 Alpha 时，ALPHA 和 alpha 也会被一并脱敏</div>
        </div>
        <div class="val">
          <div class="segs">
            <button class="opt" id="btn-case-off" onclick="setPref('words_any_case', false)">关</button>
            <button class="opt on" id="btn-case-on" onclick="setPref('words_any_case', true)">开</button>
          </div>
        </div>
      </div>
    </div>

    <!-- 自定义提取规则 -->
    <div class="row-head">
      <span class="label">自定义正则与前缀规则</span>
    </div>
    <div class="list prefs">
      <div id="rules-items"></div>
      <div class="row pref" style="background: var(--card-2); flex-wrap: wrap; gap: 8px;">
        <input type="text" class="words" id="rule-kind" placeholder="标识 (如: MY_KEY)" style="width: 120px;">
        <select id="rule-type" class="words" style="width: 90px; padding: 4px;">
          <option value="prefix">前缀匹配</option>
          <option value="regex">正则匹配</option>
        </select>
        <input type="text" class="words" id="rule-val" placeholder="例如: sk-corp- 或 sk-[a-z0-9]{20}" style="flex: 1 1 200px;">
        <button class="primary-btn" onclick="addRule()">+ 添加规则</button>
      </div>
    </div>

    <!-- 动作策略 (When a value is found) -->
    <div class="row-head">
      <span class="label">发现敏感数据时的策略 (Actions)</span>
    </div>
    <div class="list prefs" id="actions-list"></div>

    <!-- 试一试 (Try it / 在线演练) -->
    <div class="row-head">
      <span class="label">试一试 (在线演练)</span>
    </div>
    <div class="list prefs">
      <div class="playground-box">
        <textarea id="test-text">const apiKey = "sk-ant-api03-abcdef1234567890abcdef1234567890";
// 数据库连接
const dbUri = "postgres://root:AdminPassword123@192.168.1.100:5432/main";
// 客户热线
const phone = "13800138000";</textarea>
        <button class="primary-btn" onclick="runLiveTest()">▶ 立即执行脱敏测试</button>

        <div id="test-result" style="display: none;">
          <div class="test-result-panel">
            <div style="display: flex; justify-content: space-between; align-items: baseline;">
              <span class="test-sec-title">1. 发往远程大模型的报文 (已替换为占位符)</span>
              <span id="test-elapsed" style="font-size: 11px; color: var(--muted);"></span>
            </div>
            <div id="test-masked" style="color: #60a5fa; margin-top: 4px;"></div>

            <div class="test-sec-title" style="margin-top: 12px;">2. 客户端最终接收的内容 (自动还原回真实数据)</div>
            <div id="test-restored" style="color: var(--green); margin-top: 4px;"></div>
          </div>
        </div>
      </div>
    </div>
  </div>

  <div class="toast" id="toast">已保存配置</div>

  <script>
    let state = {};
    let isShowingMasked = true;

    const KIND_DEFS = [
      ["ssn", "社保号 (SSN)", true],
      ["passport", "护照号码 (Passport)", true],
      ["iban", "国际银行账号 (IBAN)", true],
      ["birthday", "出生日期 (Birthday)", true],
      ["mac", "网卡物理地址 (MAC)", true],
      ["serial", "硬件序列号 (Serial)", true],
      ["home", "主目录用户名路径", false],
      ["userhost", "系统用户与主机名", false],
      ["ip", "公网 IP 地址", false],
      ["bucket", "云存储存储桶名称", false],
    ];

    const ACTION_KINDS = [
      { key: "API_KEY", name: "API 密钥 (API Key)", desc: "各类大模型、云厂商 API Key" },
      { key: "PASSWORD", name: "数据库与系统密码", desc: "连接串、代码 assignments" },
      { key: "TOKEN", name: "访问凭证 (Token)", desc: "GitHub, JWT, Bearer Token" },
      { key: "PHONE", name: "电话号码 (Phone)", desc: "手机与固话" },
      { key: "EMAIL", name: "电子邮箱 (Email)", desc: "常见邮箱格式" },
      { key: "ID_CARD", name: "身份证件 (ID Card)", desc: "居民身份证号码等" }
    ];

    function showToast(msg) {
      const t = document.getElementById('toast');
      t.textContent = msg;
      t.classList.add('show');
      setTimeout(() => t.classList.remove('show'), 1500);
    }

    async function fetchState() {
      try {
        const res = await fetch('/v0/resource/plugins/redact/api/state');
        if (res.ok) {
          state = await res.json();
          render();
        }
      } catch (e) {}
    }

    function render() {
      document.getElementById('stat-items').textContent = Number(state.masked_items || 0).toLocaleString();
      document.getElementById('stat-distinct').textContent = Number(state.distinct_values || 0).toLocaleString();
      document.getElementById('stat-requests').textContent = Number(state.masked_requests || 0).toLocaleString();
      document.getElementById('stat-blocked').textContent = Number(state.blocked_requests || 0).toLocaleString();
      document.getElementById('stat-chunks').textContent = Number(state.stream_chunks || 0).toLocaleString();

      // 最新请求卡片 (magpie maskSawPane)
      renderLatestSaw();

      const c = state.config || {};
      updateSeg('btn-secrets-on', 'btn-secrets-off', !!c.secrets);
      updateSeg('btn-personal-on', 'btn-personal-off', !!c.personal);
      updateSeg('btn-case-on', 'btn-case-off', !!c.words_any_case);

      // Kinds
      const kindsDiv = document.getElementById('kinds-list');
      kindsDiv.innerHTML = '';
      const curKinds = c.kinds || {};
      for (const [id, label, defOn] of KIND_DEFS) {
        const isOn = curKinds[id] !== undefined ? curKinds[id] : defOn;
        const item = document.createElement('div');
        item.style.cssText = 'display:flex; justify-content:space-between; align-items:center; padding: 2px 0; font-size: 12.5px;';
        item.innerHTML = '<span>' + label + '</span>' +
          '<div class="segs">' +
          '<button class="opt ' + (!isOn ? 'on' : '') + '" onclick="setKind(\'' + id + '\', false)">关</button>' +
          '<button class="opt ' + (isOn ? 'on' : '') + '" onclick="setKind(\'' + id + '\', true)">开</button>' +
          '</div>';
        kindsDiv.appendChild(item);
      }

      // Words
      if (document.activeElement !== document.getElementById('input-words')) {
        document.getElementById('input-words').value = (c.words || []).join(', ');
      }

      // Rules
      const rulesBox = document.getElementById('rules-items');
      rulesBox.innerHTML = '';
      const rules = c.rules || [];
      if (rules.length === 0) {
        rulesBox.innerHTML = '<div class="row pref"><div class="sub">暂无自定义规则（默认使用内置 40+ 凭据规则库）</div></div>';
      } else {
        rules.forEach((r, idx) => {
          const row = document.createElement('div');
          row.className = 'rule-item';
          const matchStr = r.prefix ? ('前缀: ' + r.prefix) : ('正则: ' + r.regex);
          row.innerHTML = '<div>' +
            '<span class="rule-badge">{{' + r.kind + '_...}}</span>' +
            '<span style="color:var(--fg);">' + matchStr + '</span>' +
            '</div>' +
            '<button class="btn-text danger" onclick="removeRule(' + idx + ')">删除</button>';
          rulesBox.appendChild(row);
        });
      }

      // Actions
      const actsBox = document.getElementById('actions-list');
      actsBox.innerHTML = '';
      const curActs = c.actions || {};
      ACTION_KINDS.forEach(ak => {
        const cur = curActs[ak.key] || 'mask';
        const row = document.createElement('div');
        row.className = 'row pref';
        row.innerHTML = '<div class="who">' +
          '<div class="name">' + ak.name + '</div>' +
          '<div class="sub">' + ak.desc + '</div>' +
          '</div>' +
          '<div class="val">' +
          '<div class="segs">' +
          '<button class="opt ' + (cur === 'mask' ? 'on mask' : '') + '" onclick="setAction(\'' + ak.key + '\', \'mask\')">遮盖 (Mask)</button>' +
          '<button class="opt ' + (cur === 'warn' ? 'on warn' : '') + '" onclick="setAction(\'' + ak.key + '\', \'warn\')">记录 (Warn)</button>' +
          '<button class="opt ' + (cur === 'block' ? 'on block' : '') + '" onclick="setAction(\'' + ak.key + '\', \'block\')">阻断 (Block)</button>' +
          '</div>' +
          '</div>';
        actsBox.appendChild(row);
      });
    }

    function renderLatestSaw() {
      const saw = state.latest_saw;
      const box = document.getElementById('saw-container');
      if (!saw || !saw.Masked || saw.Masked.length === 0) {
        box.style.display = 'none';
        return;
      }
      box.style.display = 'block';
      document.getElementById('saw-hint').textContent = (saw.model || 'model') + ' · ' + saw.time + ' · 保护了 ' + saw.count + ' 处敏感项';

      const lines = isShowingMasked ? saw.Masked : (saw.Original || saw.Masked);
      const formatted = lines.map(line => {
        if (isShowingMasked) {
          return line.replace(/(\{\{[A-Z_0-9]+\}\})/g, '<span class="mo-ph">$1</span>');
        }
        return line;
      }).join('\n\n');

      document.getElementById('saw-body').innerHTML = formatted;
    }

    function toggleSawMode(showMasked) {
      isShowingMasked = showMasked;
      document.getElementById('btn-saw-masked').className = 'opt ' + (showMasked ? 'on' : '');
      document.getElementById('btn-saw-orig').className = 'opt ' + (!showMasked ? 'on' : '');
      renderLatestSaw();
    }

    function updateSeg(onId, offId, isOn) {
      document.getElementById(onId).className = 'opt ' + (isOn ? 'on' : '');
      document.getElementById(offId).className = 'opt ' + (!isOn ? 'on' : '');
    }

    async function setPref(key, val) {
      state.config[key] = val;
      await saveConfig();
    }

    async function setKind(kindId, val) {
      if (!state.config.kinds) state.config.kinds = {};
      state.config.kinds[kindId] = val;
      await saveConfig();
    }

    async function saveWords() {
      const val = document.getElementById('input-words').value;
      state.config.words = val.split(/[,，\n]/).map(s => s.trim()).filter(Boolean);
      await saveConfig();
    }

    async function setAction(kindKey, actionVal) {
      if (!state.config.actions) state.config.actions = {};
      state.config.actions[kindKey] = actionVal;
      await saveConfig();
    }

    async function addRule() {
      const kind = document.getElementById('rule-kind').value.trim();
      const type = document.getElementById('rule-type').value;
      const val = document.getElementById('rule-val').value.trim();
      if (!kind || !val) {
        alert('请填写规则标识和匹配表达式');
        return;
      }
      if (!state.config.rules) state.config.rules = [];
      const rule = { kind: kind.toUpperCase() };
      if (type === 'prefix') rule.prefix = val;
      else rule.regex = val;
      state.config.rules.push(rule);

      document.getElementById('rule-kind').value = '';
      document.getElementById('rule-val').value = '';
      await saveConfig();
    }

    async function removeRule(idx) {
      state.config.rules.splice(idx, 1);
      await saveConfig();
    }

    async function saveConfig() {
      try {
        const payload = JSON.stringify(state.config);
        const res = await fetch('/v0/resource/plugins/redact/api/config?save=' + encodeURIComponent(payload));
        if (res.ok) {
          state = await res.json();
          render();
          showToast('已保存并实时生效');
          return;
        }
      } catch (e) {}
      showToast('保存失败，请重试');
    }

    async function runLiveTest() {
      const text = document.getElementById('test-text').value;
      const btn = document.querySelector('.primary-btn');
      if (btn) btn.disabled = true;

      try {
        const res = await fetch('/v0/resource/plugins/redact/api/test?text=' + encodeURIComponent(text));
        if (res.ok) {
          const data = await res.json();
          document.getElementById('test-result').style.display = 'block';
          const highlighted = data.masked.replace(/(\{\{[A-Z_0-9]+\}\})/g, '<span class="mo-ph">$1</span>');
          document.getElementById('test-masked').innerHTML = highlighted;
          document.getElementById('test-restored').textContent = data.restored;
          document.getElementById('test-elapsed').textContent = '耗时: ' + data.elapsed + ' · 命中 ' + data.items + ' 处敏感项';
          fetchState();
          return;
        }
      } catch (e) {
      } finally {
        if (btn) btn.disabled = false;
      }

      runClientTestFallback(text);
    }

    function runClientTestFallback(text) {
      const t0 = performance.now();
      const secretMap = new Map();
      const patterns = [
        { re: /sk-[A-Za-z0-9_-]{20,}/g, tag: 'API_KEY' },
        { re: /ghp_[A-Za-z0-9]{36,}/g, tag: 'TOKEN' },
        { re: /postgres:\/\/[^:]+:([^@]+)@/g, tag: 'PASSWORD', group: 1 },
        { re: /1[3-9]\d{9}/g, tag: 'PHONE' },
        { re: /[a-zA-Z0-9_.+-]+@[a-zA-Z0-9-]+\.[a-zA-Z0-9-.]+/g, tag: 'EMAIL' }
      ];
      let masked = text;
      let count = 0;
      for (const p of patterns) {
        masked = masked.replace(p.re, (match, g1) => {
          const val = p.group ? g1 : match;
          if (!secretMap.has(val)) {
            let h = 0;
            for (let i = 0; i < val.length; i++) h = ((h << 5) - h) + val.charCodeAt(i) | 0;
            const hashStr = Math.abs(h).toString(36).substring(0, 8);
            secretMap.set(val, '{{' + p.tag + '_' + hashStr + '}}');
            count++;
          }
          const ph = secretMap.get(val);
          return p.group ? match.replace(val, ph) : ph;
        });
      }
      let restored = masked;
      for (const [val, ph] of secretMap.entries()) {
        restored = restored.split(ph).join(val);
      }
      const elapsed = ((performance.now() - t0) * 1000).toFixed(1) + ' µs';
      document.getElementById('test-result').style.display = 'block';
      const highlighted = masked.replace(/(\{\{[A-Z_0-9]+\}\})/g, '<span class="mo-ph">$1</span>');
      document.getElementById('test-masked').innerHTML = highlighted;
      document.getElementById('test-restored').textContent = restored;
      document.getElementById('test-elapsed').textContent = '模拟耗时: ' + elapsed + ' · 命中 ' + count + ' 处敏感项';
    }

    setInterval(fetchState, 5000);
    fetchState();
  </script>
</body>
</html>
`
