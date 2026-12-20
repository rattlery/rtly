$ErrorActionPreference = 'Stop'

$base = if ($env:RTLY_BASE_URL) { $env:RTLY_BASE_URL } else { 'https://github.com/rattlery/rtly/releases' }
$version = if ($env:RTLY_VERSION) { $env:RTLY_VERSION } else { 'latest' }
$dest = if ($env:RTLY_INSTALL) { $env:RTLY_INSTALL } else { Join-Path $env:LOCALAPPDATA 'rtly\bin' }

if (-not [Environment]::Is64BitOperatingSystem -or $env:PROCESSOR_ARCHITECTURE -eq 'ARM64') {
    throw 'rtly install: only Windows on x86-64 is supported'
}

$file = 'rtly_windows_amd64.zip'
$url = if ($version -eq 'latest') { "$base/latest/download" } else { "$base/download/v$($version.TrimStart('v'))" }
$tmp = Join-Path ([IO.Path]::GetTempPath()) ([IO.Path]::GetRandomFileName())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    Invoke-WebRequest -UseBasicParsing -Uri "$url/checksums.txt" -OutFile (Join-Path $tmp 'checksums.txt')
    Invoke-WebRequest -UseBasicParsing -Uri "$url/$file" -OutFile (Join-Path $tmp $file)

    $line = Get-Content (Join-Path $tmp 'checksums.txt') | Where-Object { ($_ -split '\s+')[1] -eq $file } | Select-Object -First 1
    if (-not $line) { throw "rtly install: $file is not in checksums.txt" }
    $want = ($line -split '\s+')[0]
    $got = (Get-FileHash -Algorithm SHA256 (Join-Path $tmp $file)).Hash
    if ($want -ne $got) { throw "rtly install: checksum mismatch for $file" }

    Expand-Archive -Path (Join-Path $tmp $file) -DestinationPath (Join-Path $tmp 'x')
    New-Item -ItemType Directory -Force -Path $dest | Out-Null
    Copy-Item -Force (Join-Path $tmp 'x\rtly.exe') (Join-Path $dest 'rtly.exe')
}
finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}

Write-Host "Installed rtly to $dest\rtly.exe"
if (($env:PATH -split ';') -notcontains $dest) { Write-Host "Add $dest to your PATH." }
Write-Host 'Next: rtly add <package>'
Write-Host 'Building and publishing need x86-64 Linux.'
