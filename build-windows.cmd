@echo off
setlocal
cd /d "%~dp0" || exit /b 1
go build -ldflags="-H=windowsgui" -o BJTU-Course.exe .
exit /b %errorlevel%
