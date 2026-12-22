@echo off
setlocal
cd /d "%~dp0"
where go.exe >nul 2>nul
if errorlevel 1 (
  echo Instala o Go para Windows x64 a partir de https://go.dev/dl/
  pause
  exit /b 1
)
set "CGO_ENABLED=0"
set "GOARCH=amd64"
set "GOOS=windows"
go mod download || goto :falha
go mod verify || goto :falha
go test -buildvcs=false ./... || goto :falha
go build -buildvcs=false -trimpath -ldflags="-s -w -H=windowsgui" -o CrowMakes-DriverPilot.exe . || goto :falha
echo CrowMakes-DriverPilot.exe criado nesta pasta.
pause
exit /b 0
:falha
echo Nao foi possivel concluir a compilacao.
pause
exit /b 1
