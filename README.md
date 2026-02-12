# CNL (Common Library)

CNL 是一个高性能、轻量级的 Go 核心基础库，提供了配置管理、极致性能日志系统以及外观模式（Facade）的统一入口。

## 核心特性

- **高性能日志 (log)**: 
  - **极致性能**: 采用双缓冲异步写入（Double Buffering）技术，支持零拷贝（Zero-Copy）优化。
  - **锁优化**: 关键路径采用 `sync/atomic` 无锁化处理，大幅降低高并发下的锁竞争。
  - **结构化日志**: 支持 `WithFields` 记录 Key-Value 上下文信息。
  - **自动滚动**: 内置 `rotator` 支持按文件大小自动切割及备份管理。
- **灵活配置 (cfg)**: 
  - **无锁读取**: 采用 **Copy-On-Write (CoW)** 模式，读取操作完全无锁且极致快速。
  - **热更新 (Hot Reload)**: 支持监听配置文件变化并自动加载，无需重启服务。
  - **环境感知**: 支持环境变量自动展开（`${ENV_VAR:default}`）。
  - **架构灵活**: 支持多级 Section、Slice 映射以及配置保存/加载。
  - **Schema 校验**: 提供轻量级的配置校验机制，确保配置合法性。
- **统一外观 (cor)**:
  - 提供全局单例模式的配置和日志访问入口，简化集成流程。

## 快速开始

### 1. 安装

```bash
# 进入项目目录
cd cnl
go mod tidy
```

### 2. 基本使用示例

```go
package main

import (
	"cnl/cor"
	"cnl/log"
	"cnl/cfg"
)

func main() {
	// 1. 初始化核心模块（加载配置并自动开启热更新与日志初始化）
	if err := cor.Init("config.cfg"); err != nil {
		panic(err)
	}
	defer cor.Close()

	// 2. 配置高级用法
	// 获取带默认值的配置
	port := cor.GetIntDefault("server.port", 8080)
	
	// 配置 Schema 校验
	schema := cfg.Schema{
		"env":  {Type: "string", Required: true},
		"port": {Type: "int", Required: false},
	}
	if err := cor.GetConfig().Validate(schema); err != nil {
		cor.Errorf("配置校验失败: %v", err)
	}

	// 3. 使用外观模式记录日志
	cor.Info("项目启动成功")
	cor.Infof("当前环境: %s, 端口: %d", cor.GetString("env"), port)

	// 4. 结构化日志示例
	cor.WithFields(log.Fields{
		"user_id": 10086,
		"action":  "login",
	}).Info("用户登录")
}
```

## 性能指标

在 Intel(R) Core(TM) i7-7700K 上的测试数据：

| 模块 | 模式/方法 | 性能 (ns/op) | 内存分配 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| **log** | **异步日志 (Async)** | ~240 ns/op | 0 B/op | 极致异步写入 |
| **log** | **同步日志 (Sync)** | ~2580 ns/op | 0 B/op | 传统同步写入 |
| **log** | **日志等级检查** | ~1.9 ns/op | 0 B/op | 原子操作过滤 |
| **log** | **结构化日志** | ~3400 ns/op | 384 B/op | WithFields 记录 |
| **cfg** | **无锁读取 (Get)** | ~31 ns/op | 16 B/op | CoW 优化读取 |
| **cfg** | **安全写入 (Set)** | ~280 ns/op | 352 B/op | 写时复制深拷贝 |

## 目录结构

- `cfg/`: 配置解析与管理模块
- `log/`: 高性能日志系统实现
- `cor/`: 核心入口与外观（Facade）层
- `cmd/`: 示例程序与工具

## 许可证

MIT License
