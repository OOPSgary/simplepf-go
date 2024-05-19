# Hybrid Mode 混合模式使用指南

## 功能说明
Hybrid（混合）模式允许单一端口同时处理 **TCP 和 UDP** 两种协议的转发请求。两个协议共享相同的目标地址列表，但独立处理各自的请求。

## 使用语法

```bash
./pf.exe -p hybrid -L :ListenPort/Target1:Port+Target2:Port
```

## 使用示例

### 示例 1: DNS 混合转发（TCP + UDP）
DNS 协议支持 TCP 和 UDP 两种方式查询。使用 hybrid 模式可以同时处理两种请求：

```bash
# 转发本地 53 端口（TCP 和 UDP）到远程 114.114.114.114:53
./pf.exe -p hybrid -L :53/114.114.114.114:53

# 多目标负载均衡
./pf.exe -p hybrid -L :53/8.8.8.8:53+8.8.4.4:53
```

### 示例 2: Web 服务混合转发
某些 HTTP/WebSocket 服务可能同时使用 TCP 和 UDP：

```bash
# 转发本地 8080 到远程服务器
./pf.exe -p hybrid -L :8080/backend.example.com:8080
```

### 示例 3: 指定出站 IP
```bash
# 使用特定的出站 IP 进行混合转发
./pf.exe -p hybrid -o 192.168.1.100 -L :5353/dns.server.com:53

# IPv6 出站 IP
./pf.exe -p hybrid -o 2001:db8::1 -L :53/114.114.114.114:53
```

### 示例 4: 多个混合转发规则
```bash
# 同时转发多个端口，每个端口都同时处理 TCP 和 UDP
./pf.exe -p hybrid -L :53/114.114.114.114:53 -L :5353/8.8.8.8:53
```

## 参数说明

| 参数 | 说明 | 默认值 | 示例 |
|------|------|--------|------|
| `-p hybrid` | 启用混合模式（TCP + UDP）| tcp | 必需 |
| `-L` | 转发规则 | 无 | `:53/114.114.114.114:53` |
| `-o` | 出站 IP | `[::]` | `192.168.1.1` 或 `2001:db8::1` |
| `-m` | 启用 MPTCP（Linux）| false | 无需带值 |

## 工作原理

1. **并行处理**：TCP 和 UDP 在同一端口上独立运行
   - TCP 使用 `net.Listen()` 监听传入连接
   - UDP 使用 `net.ListenUDP()` 监听 UDP 数据包

2. **会话管理**
   - TCP：每个连接一个独立的双向转发通道
   - UDP：基于源地址维持会话映射，支持往返通信

3. **负载均衡**
   - 两个协议都支持多目标转发
   - 使用随机选择目标（`rand.Intn()`）

4. **独立处理**
   - TCP 客户端连接和 UDP 数据包独立处理
   - 互不影响

## 日志输出示例

```
darwin
TCP listening on [::]:53 (hybrid mode)
UDP listening on [::]:53 (hybrid mode)
TCP 127.0.0.1:12345<>[::1]:53<>114.114.114.114:53
UDP 127.0.0.1:12346<>[::]:53<>114.114.114.114:53
```

## 场景对比

### 仅 TCP 模式
```bash
./pf.exe -p tcp -L :8080/remote:8080
```
✅ 只能转发 TCP 连接  
❌ 不能转发 UDP 数据包

### 仅 UDP 模式
```bash
./pf.exe -p udp -L :53/dns.server:53
```
✅ 只能转发 UDP 数据包  
❌ 不能转发 TCP 连接

### 混合模式 ✨
```bash
./pf.exe -p hybrid -L :8080/remote:8080
```
✅ 同时转发 TCP 连接  
✅ 同时转发 UDP 数据包  
✅ 共享目标地址列表

## 性能考虑

- **TCP**：每个连接使用独立的 goroutine 对处理双向数据流
- **UDP**：每个远程地址使用一个会话，连续处理该地址的请求

## 常见应用场景

1. **DNS 服务转发** - DNS 同时支持 TCP（大查询）和 UDP（标准查询）
2. **QUIC/HTTP3** - 底层使用 UDP 但提供 HTTP 功能
3. **VPN 网关** - 某些 VPN 协议同时使用 TCP 和 UDP
4. **游戏服务器** - 许多游戏使用 UDP（实时）+ TCP（关键消息）
5. **实时通信** - WebRTC、VoIP 等需要 TCP 和 UDP 混合

## 故障排除

### 问题: 无法同时绑定 TCP 和 UDP
**原因**: 端口权限不足或其他应用已占用
**解决**: 
- Linux/Mac: 使用 `sudo` 运行低于 1024 的端口
- 检查端口是否被占用: `netstat -an | grep :PORT`

### 问题: 只有 TCP 能工作，UDP 不行
**原因**: UDP 绑定时出错但被忽略
**解决**: 检查日志中的错误信息

## 编译和运行

```bash
# 编译
go build -o pf main.go

# 运行混合模式转发
./pf -p hybrid -L :53/114.114.114.114:53
```
