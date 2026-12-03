# CLIProxyAPI 隐私脱敏插件 (Redact Plugin)

本插件将 [magpie](https://github.com/yetone/magpie) 的高性能隐私脱敏引擎以 CLIProxyAPI 标准 C ABI 动态库插件形式实现。

## 特性

- **零侵入**：完全通过 CLIProxyAPI 官方动态插件标准加载，无需修改 CLIProxyAPI 主程序源码。
- **高性能与极低延迟**：纯 Go 内存正则与确定性哈希，请求处理耗时 <0.5ms，单 SSE chunk 还原耗时 ~1µs。
- **请求自动脱敏**：在发送给上游大模型前，自动将 API Key、私钥、Token、密码、手机号、邮箱、身份证号、银行卡号等替换为安全占位符（如 `{{SECRET_xxxx}}`）。
- **响应自动还原**：
  - 非流式 JSON 响应：自动还原所有占位符。
  - 流式 SSE 响应：实时逐 chunk 还原，并自动支持跨 chunk 被切断的占位符拼接。
- **Prompt Cache 友好**：基于 HMAC-SHA256 的确定性占位符机制，会话重放与多轮对话中相同密钥生成完全一致的占位符，保留上游 Prompt Cache 命中率。

## 编译

### 本机编译（macOS / Linux）
在 `plugins-src/redact` 目录下执行：

```bash
make build
```

- macOS 上会生成 `plugins/redact.dylib`
- Linux 上会生成 `plugins/redact.so`

### 交叉编译到 Linux 服务器（例如在 macOS 上编译给 Linux 部署）

由于 `-buildmode=c-shared` 依赖 CGO，跨平台编译建议使用目标机器或 Docker，例如：

```bash
docker run --rm -v "$(pwd)/../..:/workspace" -w /workspace/plugins-src/redact \
  golang:1.26 go build -buildmode=c-shared -o /workspace/plugins/redact.so .
```

或者直接在 Linux 服务器上执行：
```bash
cd plugins-src/redact && make build
```

## 在 CLIProxyAPI 中启用

在 CLIProxyAPI 的配置文件（如 `config.yaml`）中添加以下配置：

```yaml
plugins:
  dir: "plugins" # 插件所在目录
  configs:
    redact:
      enabled: true
      priority: 10 # 拦截器优先级
      secrets: true # 脱敏密钥、密码、Token 等
      personal: true # 脱敏手机号、邮箱、身份证、银行卡等
      # words:       # 可选：自定义需要隐藏的敏感词
      #   - "内部代号"
      #   - "敏感项目"
      # key_path: "auths/redact.key" # 可选：HMAC 密钥保存路径
```

启动 CLIProxyAPI 即可生效。
