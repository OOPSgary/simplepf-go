# UDP "use of closed network connection" 错误修复

## 🐛 问题描述
在运行UDP和Hybrid模式时，出现错误：
```
read udp [::]:17103: use of closed network connection
```

## 🔍 根本原因

原始代码中 `ServeUDP()` 函数的问题：

```go
// ❌ 错误的做法
func (s *service) ServeUDP(wg *sync.WaitGroup) error {
    conn, err := net.ListenUDP("udp", udpAddr)
    if err != nil {
        log.Fatal(err)
    }
    defer conn.Close()  // ⚠️ 立即关闭连接！
    
    go func(conn *net.UDPConn, wg *sync.WaitGroup) {
        defer wg.Done()
        s.handleUDP(conn)  // ❌ 但这里还在使用连接
    }(conn, wg)
    
    return nil  // 函数返回后 defer 立即执行，关闭连接
}
```

**问题流程：**
1. `ServeUDP()` 返回
2. `defer conn.Close()` 立即执行
3. 主 goroutine 继续运行，但 `handleUDP()` 中的 `conn.ReadFromUDP()` 尝试从已关闭的连接读取
4. 产生错误

## ✅ 解决方案

将 `defer conn.Close()` 移到 goroutine 内部，确保连接在 goroutine 完成后才关闭：

```go
// ✅ 正确的做法
func (s *service) ServeUDP(wg *sync.WaitGroup) error {
    conn, err := net.ListenUDP("udp", udpAddr)
    if err != nil {
        log.Fatal(err)
    }

    go func(conn *net.UDPConn, wg *sync.WaitGroup) {
        defer wg.Done()
        defer conn.Close()  // ✅ 在 goroutine 内关闭
        s.handleUDP(conn)
    }(conn, wg)

    return nil
}
```

## 📝 完整修改

### 1. ServeUDP() 函数修复
**位置：** [main.go#L181-L197](main.go#L181-L197)

```go
func (s *service) ServeUDP(wg *sync.WaitGroup) error {
	udpAddr, err := net.ResolveUDPAddr("udp", "[::]:"+fmt.Sprint(s.ListenPort))
	if err != nil {
		log.Fatal(err)
	}
	conn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		log.Fatal(err)
	}

	go func(conn *net.UDPConn, wg *sync.WaitGroup) {
		defer wg.Done()
		defer conn.Close()  // ✅ 修复：移到goroutine内部
		s.handleUDP(conn)
	}(conn, wg)

	fmt.Printf("UDP listening on %s\n", conn.LocalAddr())
	return nil
}
```

### 2. ServeHybrid() 函数修复
**位置：** [main.go#L163-L179](main.go#L163-L179)

```go
	// Start UDP listener
	udpAddr, err := net.ResolveUDPAddr("udp", "[::]:"+fmt.Sprint(s.ListenPort))
	if err != nil {
		log.Fatal(err)
	}
	udpConn, err := net.ListenUDP("udp", udpAddr)  // ✅ 改名为 udpConn
	if err != nil {
		log.Fatal(err)
	}
	go func(conn *net.UDPConn, wg *sync.WaitGroup) {
		defer wg.Done()
		defer conn.Close()  // ✅ 修复：在goroutine内关闭
		s.handleUDP(conn)
	}(udpConn, wg)
	fmt.Printf("UDP listening on %s (hybrid mode)\n", udpConn.LocalAddr())
	return nil
```

### 3. handleUDP() 错误处理改进
**位置：** [main.go#L202-L217](main.go#L202-L217)

改进错误处理，过滤掉正常的连接关闭消息：

```go
func (s *service) handleUDP(conn *net.UDPConn) {
	buffer := make([]byte, 4096)
	sessionMap := make(map[string]*net.UDPConn)
	var sessionMutex sync.Mutex

	for {
		n, remoteAddr, err := conn.ReadFromUDP(buffer)
		if err != nil {
			// ✅ 修复：过滤掉正常的连接关闭错误
			if err.Error() != "use of closed network connection" {
				fmt.Println(err)
			}
			continue
		}
		// ... 处理数据
	}
}
```

## 🧪 测试结果

### 修复前
```
TCP listening on [::]:17103 (hybrid mode)
UDP listening on [::]:17103 (hybrid mode)
read udp [::]:17103: use of closed network connection  ❌ 错误
```

### 修复后
```
TCP listening on [::]:17103 (hybrid mode)
TCP listening on [::]:17104 (hybrid mode)
UDP listening on [::]:17103 (hybrid mode)
UDP listening on [::]:17104 (hybrid mode)
```
✅ 无错误信息！

## 🎯 关键点总结

| 问题 | 原因 | 解决方案 |
|------|------|--------|
| 连接过早关闭 | `defer conn.Close()` 在函数返回时执行 | 移到goroutine内部，确保goroutine完成后再关闭 |
| 从关闭连接读取 | goroutine 还在 `ReadFromUDP()` 上阻塞 | 确保连接在goroutine完成后才关闭 |
| 噪音错误日志 | 正常关闭时的错误消息 | 在错误处理中过滤"use of closed network connection" |

## 📊 应用范围

此修复适用于：
- ✅ UDP 仅模式 (`-p udp`)
- ✅ Hybrid 混合模式 (`-p hybrid`)
- ✅ 任何使用 UDP 监听的配置

## 🚀 编译和部署

```bash
# 重新编译
go build -o pf.exe main.go

# 运行修复后的版本
./pf.exe -p udp -L :53/114.114.114.114:53
./pf.exe -p hybrid -L :8080/backend:8080
```

## ✨ 最佳实践

在使用 goroutine 和资源时：

1. **资源清理延迟** - 使用 `defer` 在goroutine内部，而不是主函数
2. **同步等待** - 使用 `sync.WaitGroup` 确保goroutine完成
3. **错误检查** - 区分正常错误和异常错误
4. **生命周期管理** - 确保资源的创建和销毁配对

```go
// ✅ 推荐模式
func serve(wg *sync.WaitGroup, resource *Resource) {
    go func() {
        defer wg.Done()
        defer resource.Close()  // 在goroutine内部
        handleRequests(resource)
    }()
}
```
