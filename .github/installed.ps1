$folder = "$env:LOCALAPPDATA\rtly\bin"
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Rattlery.rtly'
$winget = [bool](Get-Command winget -ErrorAction SilentlyContinue)
if (-not $winget) { Write-Host '::warning::winget is not on this runner' }

function Test-Installed($version) {
    $entry = Get-ItemProperty $key
    if ($entry.DisplayVersion -ne $version) { throw "entry says $($entry.DisplayVersion), want $version" }
    $path = (Get-Item HKCU:\Environment).GetValue('Path', '', 'DoNotExpandEnvironmentNames')
    if (@($path -split ';' | Where-Object { $_ -eq $folder }).Count -ne 1) { throw "PATH: $path" }
    if ((Get-Item "$folder\rtly.exe").VersionInfo.ProductVersion -ne $version) { throw 'wrong program' }
    if ($winget) {
        $list = winget list --name rtly --accept-source-agreements | Out-String
        Write-Host $list
        if ($list -notmatch [regex]::Escape($version)) { throw "winget list lacks $version" }
    }
}

function Test-Removed {
    $waited = [Diagnostics.Stopwatch]::StartNew()
    while ((Test-Path $folder) -and $waited.Elapsed.TotalSeconds -lt 60) { Start-Sleep -Milliseconds 200 }
    Write-Host ('waited {0:n1} s for the folder to go' -f $waited.Elapsed.TotalSeconds)
    if (Test-Path $folder) {
        Get-ChildItem $folder -Force | Format-Table Name, Length, LastWriteTime | Out-String | Write-Host
        Get-CimInstance Win32_Process -Filter "Name LIKE 'rtly%' OR Name = 'powershell.exe'" |
            Format-List ProcessId, Name, CommandLine | Out-String | Write-Host
        throw "$folder is left"
    }
    if (Test-Path $key) { throw 'the uninstall entry is left' }
    $path = (Get-Item HKCU:\Environment).GetValue('Path', '', 'DoNotExpandEnvironmentNames')
    if ($path -split ';' -contains $folder) { throw 'the PATH entry is left' }
}

function Invoke-Winget([string[]]$arguments) {
    $verb = $arguments[0]
    $run = Start-Process winget -ArgumentList $arguments -NoNewWindow -PassThru
    $null = $run.Handle
    if (-not $run.WaitForExit(180000)) {
        Get-Process | Where-Object { $_.MainWindowTitle -or $_.Name -match 'rtly|smartscreen' } |
            Format-Table Id, Name, MainWindowTitle | Out-String | Write-Host
        throw "winget $verb did not end within 3 minutes"
    }
    if ($run.ExitCode -ne 0) { throw "winget $verb ended with $($run.ExitCode)" }
}
