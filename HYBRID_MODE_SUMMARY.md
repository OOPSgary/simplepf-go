# Hybrid Mode 实现总结

## ✨ 新增功能
已成功添加 **hybrid（混合）模式**，允许单一端口同时处理 **TCP 和 UDP** 协议。

## 📝 主要改动

### 1. 命令行参数更新
```
-p string
    protocol: tcp, udp, or hybrid (default "tcp")
```

### 2. 新增 `ServeHybrid()` 方法
- 同时启动 TCP 和 UDP 监听器
- 共享目标地址列表
- 独立处理两种协议的请求

### 3. 协议路由逻辑
```go
func (s *service) Serve(wg *sync.WaitGroup) error {
    if s.Protocol == "udp" {
        return s.ServeUDP(wg)
    } else if s.Protocol == "hybrid" {
        return s.ServeHybrid(wg)
    }
    return s.ServeTCP(wg)
}
```

## 🚀 使用示例

### TCP + UDP 混合转发（DNS）
```bash
./pf.exe -p hybrid -L :53/114.114.114.114:53
```

### 多目标负载均衡
```bash
./pf.exe -p hybrid -L :53/8.8.8.8:53+8.8.4.4:53
```

### 指定出站 IP
```bash
./pf.exe -p hybrid -o 192.168.1.1 -L :8080/backend.com:8080
```

### 多个混合转发规则
```bash
./pf.exe -p hybrid \
  -L :53/dns.server:53 \
  -L :443/web.server:443
```

## 📂 文件列表

| 文件 | 说明 |
|------|------|
| `main.go` | 核心代码，添加了 `ServeHybrid()` 方法 |
| `pf.exe` | 编译后的可执行文件（Windows）|
| `UDP_FORWARD_GUIDE.md` | UDP 转发详细指南 |
| `HYBRID_MODE_GUIDE.md` | Hybrid 混合模式详细指南 ✨ |
| `HYBRID_DEMO.bat` | Hybrid 模式演示脚本 ✨ |

## 🔄 工作流程

### Hybrid Mode 架构
```
Port 8080
├── TCP Listener (使用 net.Listen)
│   └── Connection → TCP Handler → Target
└── UDP Listener (使用 net.ListenUDP)
    └── UDP Packet → Session Map → Target
```

## ✅ 编译和运行

```bash
# 编译
go build -o pf.exe main.go

# TCP 模式
./pf.exe -p tcp -L :8080/remote:8080

# UDP 模式
./pf.exe -p udp -L :53/114.114.114.114:53

# Hybrid 模式 ✨
./pf.exe -p hybrid -L :8080/remote:8080
```

## 🎯 应用场景

1. **DNS 服务** - 同时支持 TCP（大查询）和 UDP（标准查询）
2. **VPN 网关** - 需要 TCP 和 UDP 混合支持
3. **游戏服务器** - UDP 实时数据 + TCP 关键消息
4. **实时通信** - WebRTC、VoIP 混合协议
5. **负载均衡** - 统一入口处理多协议流量

## 🔧 技术实现细节

### TCP 处理
- 每个连接使用独立 goroutine
- 双向 `io.Copy()` 实现数据转发
- 支持 MPTCP（Linux）

### UDP 处理
- 会话映射基于源地址
- 每个源地址维持一个连接状态
- 自动处理请求-响应配对

### 混合模式
- TCP 和 UDP 独立运行
- 共享目标地址列表
- 都支持多目标负载均衡

## 📊 对比表

| 功能 | TCP | UDP | Hybrid |
|------|-----|-----|--------|
| 处理 TCP | ✅ | ❌ | ✅ |
| 处理 UDP | ❌ | ✅ | ✅ |
| 多目标 | ✅ | ✅ | ✅ |
| 负载均衡 | ✅ | ✅ | ✅ |
| 单个端口 | ✅ | ✅ | ✅ |
| 共享目标 | - | - | ✅ |

## 🎓 学习资源

- 查看 [HYBRID_MODE_GUIDE.md](HYBRID_MODE_GUIDE.md) 了解详细用法
- 查看 [UDP_FORWARD_GUIDE.md](UDP_FORWARD_GUIDE.md) 了解 UDP 特性
- 运行 `HYBRID_DEMO.bat` 查看使用示例

## ✨ 总结

hybrid 模式提供了一个强大而灵活的解决方案，能够在单一端口上同时处理 TCP 和 UDP 流量，特别适合 DNS、VPN、游戏服务器等需要混合协议支持的应用场景。
