go build -ldflags "-s -w "
set GOOS=linux
go build -ldflags "-s -w "
set GOARCH=arm64
go build -ldflags "-s -w " -o pfarm
start /b upx --lzma .\pf.exe
start /b upx --lzma .\pf
start /b upx --lzma .\pfarm
timeout /t 1 /nobreak >nul
:wait_compress
tasklist | find /i "upx.exe" >nul 2>&1
if %errorlevel% equ 0 (
    timeout /t 1 /nobreak >nul
    goto wait_compress
)
