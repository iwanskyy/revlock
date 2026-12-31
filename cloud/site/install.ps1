# Installs revlock.exe for the current user. Nothing runs as administrator. First test version for Windows.
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
$base = "https://github.com/iwanskyy/revlock/releases/latest/download"
$dir = Join-Path $env:LOCALAPPDATA "Programs\Revlock"
if (-not (Get-Command git -ErrorAction SilentlyContinue)) { throw "Git for Windows is required: https://git-scm.com" }
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
$v = (Invoke-WebRequest -UseBasicParsing "$base/VERSION").Content
if ($v -is [byte[]]) { $v = [Text.Encoding]::UTF8.GetString($v) }
$v = $v.Trim()
if ($v -notmatch '^v\d[\w.-]*$') { throw "unexpected version: $v" }
$f = "revlock_${v}_windows_$arch.zip"
$tmp = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid())
New-Item -ItemType Directory $tmp | Out-Null
try {
  Write-Host "Downloading revlock $v for windows/$arch"
  Invoke-WebRequest -UseBasicParsing "$base/$f" -OutFile "$tmp\$f"
  Invoke-WebRequest -UseBasicParsing "$base/checksums_$v.txt" -OutFile "$tmp\sums"
  $want = (Get-Content "$tmp\sums" | Where-Object { $_ -match "\s$([regex]::Escape($f))$" }) -replace '\s.*', ''
  $got = (Get-FileHash "$tmp\$f" -Algorithm SHA256).Hash.ToLower()
  if (-not $want -or $want -ne $got) { throw "the checksum does not match, nothing was installed" }
  Expand-Archive "$tmp\$f" "$tmp\x"
  New-Item -ItemType Directory -Force $dir | Out-Null
  # A running program cannot be replaced, but it can be moved aside.
  if (Test-Path "$dir\revlock.exe") {
    & "$dir\revlock.exe" daemon stop 2>$null | Out-Null
    Remove-Item "$dir\revlock.old.exe" -Force -ErrorAction SilentlyContinue
    Move-Item "$dir\revlock.exe" "$dir\revlock.old.exe" -Force
  }
  Move-Item "$tmp\x\revlock.exe" "$dir\revlock.exe"
} finally { Remove-Item -Recurse -Force $tmp }
$path = [Environment]::GetEnvironmentVariable("Path", "User")
if (($path -split ";") -notcontains $dir) { [Environment]::SetEnvironmentVariable("Path", "$path;$dir".Trim(";"), "User"); $env:Path += ";$dir" }
Write-Host "Installed $dir\revlock.exe"
Write-Host "Checks run in containers, so you also need Docker Desktop or Podman."
Write-Host "Next: run 'revlock ui' to open the app."
