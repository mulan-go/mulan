# Mulan 木兰

[![Go Report Card](https://goreportcard.com/badge/github.com/mulan-go/mulan/app)](https://goreportcard.com/report/github.com/mulan-go/mulan/app)
[![GoDoc](https://godoc.org/github.com/mulan-go/mulan/app?status.svg)](https://godoc.org/github.com/mulan-go/mulan/app)
[![License](https://img.shields.io/github/license/mulan-go/mulan.svg)](https://github.com/mulan-go/mulan/blob/main/LICENSE)

Mulan 是一个面向 Go 应用的轻量级启动框架。  
它把 **命令行入口、配置加载、环境变量注入、日志接入、服务生命周期管理** 这些常见能力收拢到一起，适合拿来做服务程序的统一启动层。

## 特性

- 基于 `cobra` 的命令行入口
- 基于 `viper` 的配置加载
- 自动读取环境变量
- `New` 自动加载 `.env`，`NewWithOptions` 支持独立实例
- 内置 `version` 命令
- 统一管理多个服务的 `Serve / Shutdown / Close`
- 默认接入 `zap` 日志
- 支持启动前预初始化逻辑

## 安装

```bash
go get github.com/mulan-go/mulan/app
```

## 选择启动方式

| 入口 | 配置与初始化 | 服务退出条件 |
| --- | --- | --- |
| `app.Execute(ctx)` | 根命令解析参数、加载配置并执行 `SetPreInit` | 默认托管服务，直到服务报错、上下文取消、收到退出信号或调用方停止应用 |
| `app.Execute(ctx, action)` | 根命令完成相同的初始化 | 由 `action` 决定启动哪些服务以及何时返回 |
| `app.ServeContext(ctx)` | 直接启动已注册的服务，跳过 CLI 和配置加载 | 所有 `Serve` 返回、服务报错、上下文取消或调用方停止应用 |
| `app.Serve()` | 等同于 `app.ServeContext(context.Background())` | 适合由外部管理退出的服务 |

仅默认的根命令处理系统信号。内置 `version`、帮助和自定义子命令都可以独立运行，即使配置文件损坏也能查看版本。通过 `RootCmd()` 注册的 Cobra 预执行钩子在加载配置前运行，需要读取配置的初始化逻辑请放在 `SetPreInit`。

### 构造应用

`mulan.New(meta, cfg)` 适合单应用进程。它尝试加载当前目录的 `.env`，沿用创建时的 `zap.L()` 和全局 Viper，兼容在创建应用之后、执行根命令之前调用 `vault.Inject` 的用法。多个 `New` 实例共享配置，调用方需要协调对全局 Viper 的读写。

在测试、嵌入式程序或多实例进程中，使用 `NewWithOptions`。传入 `mulan.Options{}` 时，每个应用使用独立的 Viper、静默日志和 10 秒的优雅关闭期限。它跳过 `.env` 加载，仍按应用名读取已有的进程环境变量。

```go
source := viper.New()
source.SetDefault("web.port", 8080)
app := mulan.NewWithOptions(meta, cfg, mulan.Options{
    Viper:           source,
    Logger:          logger,
    ShutdownTimeout: 15 * time.Second,
})
```

每个实例应使用各自的配置对象、Viper、命令和 FlagSet。显式提供的 Viper 由应用直接使用，`app.UnmarshalConfig(&other)` 也从同一来源解码。独立实例需要远程配置时，在启动前调用该实例的 `source.Set` 写入配置。

两个构造函数都保留已有的全局 Zap 日志。若进程未安装日志，Zap 默认保持静默。可以用 `app.SetLogger(logger)` 设置本应用的日志。调用方负责同步和关闭自己创建的日志资源。

### 服务接口

`app/service` 只依赖标准库。HTTP 服务、任务消费者和其他组件都可以实现同一接口。

```go
type Servicer interface {
    Serve() error
    Shutdown(context.Context) error
    Close() error
}
```

## 快速开始

下面的服务使用标准库 `net/http`，默认监听 `127.0.0.1:8080`。在 `SetPreInit` 中创建服务器，可以使用配置文件或环境变量指定的端口。需要使用 Gin 时，可参考[组合 app 与 web 的示例](../README.md#快速开始)。

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mulan-go/mulan/app"
)

type webService struct {
	*http.Server
}

func (s *webService) Serve() error {
	err := s.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func main() {
	var cfg struct {
		Web struct {
			Port int `json:"port"`
		} `json:"web"`
	}
	cfg.Web.Port = 8080
	app := mulan.New(&mulan.Meta{Name: "demo", Version: "1.0.0"}, &cfg)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "Hello, Mulan!")
	})
	app.SetPreInit(func(context.Context) error {
		// 配置加载完成后再确定监听地址。
		app.AddService(&webService{&http.Server{
			Addr:              fmt.Sprintf("127.0.0.1:%d", cfg.Web.Port),
			Handler:           mux,
			ReadHeaderTimeout: 5 * time.Second,
		}})
		return nil
	})
	if err := app.Execute(context.Background()); err != nil {
		panic(err)
	}
}
```

## 配置加载

### 配置来源与优先级

使用 `-c` 或 `--config` 指定配置文件，省略时在当前目录查找 `config.*`。同一键的取值优先级从高到低为 `viper.Set`（包括 Vault 注入）、已绑定且显式传入的命令行参数、环境变量、配置文件与默认值。

默认配置文件缺失时仍可使用环境变量和命令行参数。即使没有绑定 FlagSet，也可以按结构体的 `json` 字段名为嵌套配置设置环境变量。显式指定的文件无法读取，或配置文件格式有误时，`Execute` 会在启动服务前返回错误。

### 默认内置参数

```bash
-c, --config   配置文件路径
-d, --debug    调试级别，可重复传入
```

例如：

```bash
go run . --config ./config.yaml
go run . -d
go run . -d -d
```

## 环境变量规则

执行根命令时，框架按配置结构体的 `json` 标签映射环境变量。

- 前缀：`app.Name`
- `.` 会转成 `_`
- `-` 会转成 `_`

例如应用名为：

```text
demo
```

配置字段类似：

```yaml
web:
  port: 8080
```

则可以通过环境变量覆盖：

```bash
DEMO_WEB_PORT=8080
```

## 版本命令

框架内置了 `version` 命令，也支持别名 `v`：

```bash
go run . version
go run . v
```

输出内容可能包含：

- Name
- CNName
- ID
- Version
- Commit
- BuildAt
- Description

如果 `Commit` 或 `BuildAt` 没有手动传入，框架会尝试从构建信息里读取。

## 常用用法

### 添加服务

```go
app.AddService(webSrv, jobSrv, grpcSrv)
```

多个服务会被统一托管。

### 添加自定义命令

```go
app.AddCommand(cmd1, cmd2)
```

框架保留 `version` 和 `v`。使用 `app.SetVersionCmd(cmd)` 替换版本命令，传入 `nil` 可以恢复默认实现。内置版本命令使用 Cobra 输出流，支持 `app.RootCmd().SetOut(w)`。

### 添加 FlagSet

```go
app.AddFlagSet(fs)
```

### 绑定 flags 到配置系统

```go
app.BindFlags()
```

调用 `BindFlags()` 后，框架会在根命令完成解析时绑定本地和持久参数。可在 `AddFlagSet` 前后调用。省略时仅绑定内置的 `config` 和 `debug`。

### 启动前预处理

```go
app.SetPreInit(func(ctx context.Context) error {
    // 比如初始化外部资源、校验环境、注册监控
    return nil
})
```

## 服务生命周期

1. 在调用 `Execute` 前完成命令、参数和钩子注册。服务可以提前注册，也可以在 `SetPreInit` 中根据最终配置创建。配置加载或预初始化失败会阻止服务启动。
2. 框架并行调用各个服务的 `Serve()`。默认 CLI 允许服务在启动后台任务后返回 `nil`，此时仍会等待退出请求。直接调用 `ServeContext` 时，建议让服务的 `Serve()` 阻塞到自身工作结束。
3. 收到 `SIGTERM` 或执行上下文被取消时，框架保留上下文中的值并创建独立超时，调用各服务的 `Shutdown(ctx)`。默认期限为 10 秒，可用 `Options.ShutdownTimeout` 修改。服务实现需要响应 `ctx.Done()`。调用方主动传给 `app.Shutdown(ctx)` 的上下文按原样使用。
4. 收到中断信号或服务启动失败时，框架并行调用 `Close()`。外部也可以在运行期间调用 `Shutdown` 或 `Close` 结束等待。需要强制中断正在进行的优雅关闭时，可以调用 `Close`，服务实现应能处理这两个方法的并发调用。
5. 同一实例重复并发执行命令或重复启动服务时返回 `mulan.ErrAlreadyRunning`。请在服务启动前完成注册，运行期间避免修改命令、配置和服务列表。

若启动前上下文已经取消，框架直接返回上下文错误。运行中取消会保留取消错误和关闭错误。多项关闭失败按服务注册顺序合并，调用方可以通过 `errors.Is` 或 `errors.As` 检查。

## 推荐项目结构

你可以按下面方式组织启动代码：

```text
.
├── cmd/
│   └── app/
│       └── main.go
├── internal/
│   ├── config/
│   ├── server/
│   └── biz/
├── config.yaml
└── .env
```

如果你的项目有多个服务，可以把 HTTP、gRPC、任务消费者分别实现成不同的 `Servicer`，再统一注册到 `App`。

## 一个简单配置示例

```yaml
web:
  port: 8080
```

对应配置结构体：

```go
type Config struct {
    Web WebConfig `json:"web" yaml:"web"`
}

type WebConfig struct {
    Port int `json:"port" yaml:"port"`
}
```

## 许可证

本项目基于 [MIT](LICENSE) 开源。
