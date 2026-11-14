@echo off
chcp 65001 >nul
cd /d "%~dp0"
if not exist cloudflared.exe (
  echo [!] Nait cloudflared.exe: https://github.com/cloudflare/cloudflared/releases/latest
  echo     (cloudflared-windows-amd64.exe) i polozhite ryadom s etim faylom.
  pause & exit /b 1
)
echo Zapusk HTTPS-tunnelya k serveru localhost:8080 ...
echo V oknhe poyavitsya ssylka https://....trycloudflare.com - eto vash sayt.
cloudflared.exe tunnel --url http://localhost:8080
pause
