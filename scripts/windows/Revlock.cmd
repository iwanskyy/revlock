@echo off
rem Revlock na Windows: jeden plik. Z WSL (Linux w Windows) dziala wszystko, razem z agentami AI.
setlocal
cd /d "%~dp0"
wsl -e true >nul 2>&1
if errorlevel 1 goto nowsl
wsl --cd "%~dp0." sh ./wsl.sh
goto end

:nowsl
echo.
echo Do agentow AI i roju potrzebny jest WSL, czyli Linux wbudowany w Windows.
choice /c TN /m "T - zainstaluj WSL teraz, N - uruchom bez agentow"
if errorlevel 2 goto native
powershell -NoProfile -Command "Start-Process wsl.exe -ArgumentList '--install' -Verb RunAs"
echo Po instalacji uruchom komputer ponownie, dokoncz zakladanie Ubuntu i kliknij ten plik jeszcze raz.
goto end

:native
set "B=%USERPROFILE%\.revlock-try"
if not exist "%B%" mkdir "%B%"
set "A=amd64"
if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "A=arm64"
tar -xf "revlock_v@V@_windows_%A%.zip" -C "%B%"
set "REVLOCK_HOME=%USERPROFILE%\revlock-test"
"%B%\revlock.exe" ui --local

:end
pause
