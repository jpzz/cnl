# CNL (Common Library)

CNL 是一个高性能、轻量级的 Go 核心基础库，旨在为应用程序提供极致性能的日志系统、灵活的配置管理以及统一的外观模式（Facade）接入。

## 核心架构

CNL 采用分层设计，确保各模块职责清晰且高度可复用：

```mermaid
graph TD
    App[应用程序] --> Cor[cor: 统一外观层]
    Cor --> Cfg[cfg: 配置管理模块]
    Cor --> Log[log: 高性能日志模块]
    
    subgraph "cfg 模块"
        Cfg --> Parser[解析器: 支持 INI/嵌套/多行]
        Cfg --> Binder[绑定器: 反射元数据缓存优化]
        Cfg --> Validator[校验器: Schema 规则校验]
    end
    
    subgraph "log 模块"
        Log --> AsyncWriter[异步写入器: 双缓冲技术]
        Log --> Rotator[滚动策略: 按大小/备份数]
        Log --> Formatter[格式化器: 零拷贝/彩色/调用者]
    end
```

## 模块功能与技术要点

### 1. 极致性能日志 (log)
- **高性能写入**: 采用双缓冲异步写入（Double Buffering）技术，通过 `sync.Cond` 实现生产者-消费者模型，大幅减少 IO 阻塞。
- **内存优化**: 关键路径使用 `sync.Pool` 管理字节缓冲区，结合 `strconv.Append` 等非分配 API 实现极致低分配。
- **无锁等级过滤**: 日志等级检查采用 `sync/atomic` 原子操作，读取开销极低。
- **结构化日志**: 支持 `WithFields` 链式调用，提供强类型的上下文记录。
- **灵活输出**: 支持多输出流（Streams），可同时输出到控制台、多个文件，并支持各自独立的级别和颜色配置。
- **自动滚动**: 内置 `rotator` 支持按文件大小自动切割及多版本备份管理。

### 2. 灵活配置管理 (cfg)
- **无锁读取**: 基于 **Copy-On-Write (CoW)** 模式，通过 `atomic.Value` 实现配置的秒级热交换，读取操作完全无锁。
- **高性能绑定**: `Bind` 功能引入**反射元数据缓存**，规避了原生反射重复扫描结构体的开销。
- **环境感知**: 深度集成环境变量扩展，支持 `${VAR:default}` 语法及 `EXE_DIR` / `CONF_DIR` 自动注入。
- **Schema 校验**: 提供强类型的规则校验机制，支持必填项、类型检查及路径解析。

### 3. 统一外观模式 (cor)
- **单例内核**: `Kernel` 管理所有组件生命周期，支持组件化注册。
- **一键集成**: 通过 `cor.Init("config.cfg")` 自动完成配置加载、热更新监听、日志初始化。
- **环境预设**: 自动注入执行路径和配置路径环境变量，简化跨平台部署。

## 性能参考

*测试环境: Intel(R) Core(TM) i7-7700K | Windows 10 | Go 1.21+*

| 模块 | 操作类型 | 性能 (ns/op) | 内存分配 | 技术手段 |
| :--- | :--- | :--- | :--- | :--- |
| **log** | 异步日志 (Async) | ~240 | 0 B/op | 双缓冲 + 缓冲池 |
| **log** | 等级检查 | ~1.8 | 0 B/op | 原子操作 |
| **cfg** | 无锁读取 (Get) | ~30 | 16 B/op | CoW + 原子交换 |
| **cfg** | 结构体绑定 (Bind) | ~450 | 128 B/op | 反射元数据缓存 |

## 快速上手

### 初始化
```go
import "cnl/cor"

func main() {
    // 初始化内核（加载配置、日志及热更新）
    if err := cor.Init("app.cfg"); err != nil {
        panic(err)
    }
    defer cor.Close()
    
    cor.Info("CNL 系统启动成功")
}
```

### 配置绑定与校验
```go
type ServerOpts struct {
    Host string `cfg:"host"`
    Port int    `cfg:"port"`
}

var opts ServerOpts
cor.Bind("server", &opts) // 自动从 [server] 节点绑定
```

### 结构化日志
```go
cor.WithFields(log.Fields{
    "trace_id": "8888",
    "user":     "admin",
}).Infof("处理请求: %s", action)
```

## 目录结构
- `cfg/`: 配置解析、CoW 存储、反射缓存绑定、Schema 校验。
- `log/`: 异步双缓冲写入、自动滚动、结构化日志。
- `cor/`: 内核管理、外观模式封装、自动初始化。
- `cmd/`: 模块示例与集成演示。

## 许可证
[MIT License](LICENSE)
