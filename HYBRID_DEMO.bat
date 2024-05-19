@echo off
REM Hybrid Mode Demo Script - 混合模式演示脚本

echo.
echo ====================================
echo   simplepf-go Hybrid Mode Demo
echo ====================================
echo.
echo This script demonstrates the hybrid mode that supports both TCP and UDP
echo 此脚本演示支持 TCP 和 UDP 的混合模式
echo.

echo.
echo 1. TCP Only Mode (TCP 仅模式)
echo    Command: pf.exe -p tcp -L :8001/127.0.0.1:9001
echo    Usage: 仅转发 TCP 连接
echo.

echo.
echo 2. UDP Only Mode (UDP 仅模式)
echo    Command: pf.exe -p udp -L :8002/127.0.0.1:9002
echo    Usage: 仅转发 UDP 数据包
echo.

echo.
echo 3. Hybrid Mode (混合模式) ✨ NEW!
echo    Command: pf.exe -p hybrid -L :8003/127.0.0.1:9003
echo    Usage: 同时转发 TCP 连接 和 UDP 数据包
echo           Single port handles BOTH TCP and UDP traffic
echo.

echo.
echo DNS Example (DNS 示例):
echo.
echo   Hybrid DNS forwarder:
echo   pf.exe -p hybrid -L :53/114.114.114.114:53
echo.
echo   Test TCP DNS:
echo   nslookup -vc example.com 127.0.0.1
echo.
echo   Test UDP DNS:
echo   nslookup example.com 127.0.0.1
echo.
echo   Both requests will be forwarded to the same target!
echo   两种请求都将被转发到同一个目标!
echo.

echo.
echo Load Balancing Example (负载均衡示例):
echo.
echo   pf.exe -p hybrid -L :53/8.8.8.8:53+8.8.4.4:53+1.1.1.1:53
echo.
echo   - TCP and UDP requests are randomly distributed
echo   - TCP 和 UDP 请求被随机分配到多个目标
echo.

echo.
echo Outbound IP Example (指定出站 IP):
echo.
echo   pf.exe -p hybrid -o 192.168.1.100 -L :8080/backend.com:8080
echo.
echo   - Specify which IP to use for outgoing connections
echo   - 指定用于出站连接的 IP
echo.

echo.
echo Multiple Rules Example (多规则示例):
echo.
echo   pf.exe -p hybrid -L :53/dns.server:53 -L :443/web.server:443
echo.
echo   - Each port handles both TCP and UDP independently
echo   - 每个端口独立处理 TCP 和 UDP
echo.

echo.
echo ====================================
echo For more information, see:
echo - UDP_FORWARD_GUIDE.md (UDP 转发指南)
echo - HYBRID_MODE_GUIDE.md (混合模式指南)
echo ====================================
echo.

pause
