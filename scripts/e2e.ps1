# End-to-end check: wrangler dev relay + mpc.exe + MCP (inspector CLI) + REST.
# Windows PowerShell 5.1 compatible. Never touches the real %APPDATA%\Mpc or the real HKCU Run value.
# Usage: powershell -ExecutionPolicy Bypass -File scripts/e2e.ps1
#        add -RelayUrl https://<your-relay> to test a deployed relay instead of starting wrangler dev.
param([string]$RelayUrl = '')
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8

$root = Split-Path -Parent $PSScriptRoot
$relayDir = Join-Path $root 'relay'
$exe = Join-Path $root 'agent\dist\mpc.exe'
$remote = $RelayUrl -ne ''
$relayUrl = if ($remote) { $RelayUrl.TrimEnd('/') } else { 'http://127.0.0.1:8787' }

# wrangler/miniflare needs Node >= 22.19; prefer the known local install if present.
$node22 = Join-Path $env:USERPROFILE '.local\share\node-22\node-v22.23.5-win-x64'
if (Test-Path (Join-Path $node22 'node.exe')) { $env:Path = "$node22;$env:Path" }

$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ('mpc-e2e-' + [guid]::NewGuid().ToString('N').Substring(0, 8))
$appData = Join-Path $tmp 'appdata'
$work = Join-Path $tmp 'work'
$persist = Join-Path $tmp 'wrangler-state'
$uiFile = Join-Path $tmp 'ui-url.txt'
$wranglerLog = Join-Path $tmp 'wrangler.log'
$wranglerErr = Join-Path $tmp 'wrangler.err.log'
New-Item -ItemType Directory -Force -Path $appData, $work, $persist | Out-Null

$script:wrangler = $null
$script:mpc = $null
$script:failed = $null

function Fail([string]$msg) { throw "CHECK FAILED: $msg" }

function Stop-Tree($proc) {
    if ($null -eq $proc) { return }
    try { & taskkill.exe /PID $proc.Id /T /F 2>$null | Out-Null } catch { }
}

# Returns @{Status=int; Body=string}; never throws on non-2xx (HttpClient, so error bodies are always readable).
Add-Type -AssemblyName System.Net.Http
$script:http = New-Object System.Net.Http.HttpClient
$script:http.Timeout = [TimeSpan]::FromSeconds(90)
function Invoke-Http([string]$Method, [string]$Url, [hashtable]$Headers = @{}, [string]$Body = $null) {
    $req = New-Object System.Net.Http.HttpRequestMessage([System.Net.Http.HttpMethod]::new($Method), $Url)
    foreach ($k in $Headers.Keys) { [void]$req.Headers.TryAddWithoutValidation($k, [string]$Headers[$k]) }
    if (-not [string]::IsNullOrEmpty($Body)) {
        $req.Content = New-Object System.Net.Http.StringContent($Body, [System.Text.Encoding]::UTF8, 'application/json')
    }
    $resp = $script:http.SendAsync($req).GetAwaiter().GetResult()
    $text = $resp.Content.ReadAsStringAsync().GetAwaiter().GetResult()
    $status = [int]$resp.StatusCode
    $resp.Dispose(); $req.Dispose()
    return @{ Status = $status; Body = $text }
}

# Runs the MCP inspector CLI and returns stdout as one string; fails the check on non-zero exit.
function Invoke-Inspector([string[]]$ToolArgs, [int]$TimeoutSec = 120) {
    $outF = Join-Path $tmp ('insp-' + [guid]::NewGuid().ToString('N').Substring(0, 6) + '.out')
    $errF = $outF + '.err'
    $quoted = @('-y', '@modelcontextprotocol/inspector', '--cli', $script:mcpUrl, '--transport', 'http')
    $quoted += $ToolArgs | ForEach-Object { if ($_ -match '[\s"]') { '"' + ($_ -replace '"', '\"') + '"' } else { $_ } }
    $p = Start-Process -FilePath 'npx.cmd' -ArgumentList $quoted -WindowStyle Hidden -PassThru `
        -RedirectStandardOutput $outF -RedirectStandardError $errF
    $null = $p.Handle   # cache the handle so ExitCode is readable after exit
    if (-not $p.WaitForExit($TimeoutSec * 1000)) {
        Stop-Tree $p
        Fail "inspector timed out after $TimeoutSec s for [$($ToolArgs -join ' ')]"
    }
    $p.WaitForExit()
    $text = [System.IO.File]::ReadAllText($outF, [System.Text.Encoding]::UTF8)
    if ($p.ExitCode -ne 0) { Fail "inspector exit $($p.ExitCode) for [$($ToolArgs -join ' ')]: $text $([System.IO.File]::ReadAllText($errF))" }
    return $text
}

function Get-ToolText([string]$InspectorJson) {
    $o = $InspectorJson | ConvertFrom-Json
    return (($o.content | ForEach-Object { $_.text }) -join "`n")
}

try {
    if (-not (Test-Path $exe)) { Fail "mpc.exe not built: $exe (run scripts/build.ps1)" }

    # 1. relay (wrangler dev, or the deployed relay given by -RelayUrl)
    if ($remote) {
        $r = Invoke-Http 'GET' "$relayUrl/"
        if ($r.Status -ne 200 -or $r.Body -ne 'Mpc relay') { Fail "relay at $relayUrl answered $($r.Status): $($r.Body)" }
        Write-Output "PASS relay up ($relayUrl)"
    } else {
    $busy = $false
    try { $c = New-Object System.Net.Sockets.TcpClient; $c.Connect('127.0.0.1', 8787); $busy = $true; $c.Close() } catch { }
    if ($busy) { Fail 'port 8787 is already in use (stale wrangler/workerd?); stop it and re-run' }
    Write-Output 'Starting relay (wrangler dev)...'
    $script:wrangler = Start-Process -FilePath 'npx.cmd' `
        -ArgumentList @('wrangler', 'dev', '--port', '8787', '--ip', '127.0.0.1', '--persist-to', "`"$persist`"") `
        -WorkingDirectory $relayDir -WindowStyle Hidden -PassThru `
        -RedirectStandardOutput $wranglerLog -RedirectStandardError $wranglerErr
    $ready = $false
    for ($i = 0; $i -lt 90; $i++) {
        if ($script:wrangler.HasExited) { Fail "wrangler exited early: $(Get-Content $wranglerLog, $wranglerErr -Raw)" }
        try {
            $r = Invoke-Http 'GET' "$relayUrl/"
            $ready = $true; break
        } catch { $script:lastProbe = "$_"; Start-Sleep -Seconds 1 }
    }
    if ($script:wrangler.HasExited) { Fail 'our wrangler process exited (port conflict or startup error)' }
    if (-not $ready) { Fail ("relay did not come up within 90 s (probe error: $script:lastProbe)") }
    Write-Output 'PASS relay up'
    }

    # 2. mpc.exe with isolated APPDATA and no relay configured (the user enters it on the page)
    $realAppData = $env:APPDATA
    $realRelayEnv = $env:MPC_RELAY_URL
    $env:APPDATA = $appData
    $env:MPC_NO_BROWSER = '1'
    $env:MPC_UI_URL_FILE = $uiFile
    Remove-Item Env:MPC_RELAY_URL -ErrorAction SilentlyContinue
    try {
        $script:mpc = Start-Process -FilePath $exe -PassThru -WindowStyle Hidden
    } finally {
        $env:APPDATA = $realAppData
        Remove-Item Env:MPC_NO_BROWSER, Env:MPC_UI_URL_FILE -ErrorAction SilentlyContinue
        if ($null -ne $realRelayEnv) { $env:MPC_RELAY_URL = $realRelayEnv }
    }
    for ($i = 0; $i -lt 30 -and -not (Test-Path $uiFile); $i++) { Start-Sleep -Seconds 1 }
    if (-not (Test-Path $uiFile)) { Fail 'mpc.exe did not write the UI url file' }
    $uiUrl = (Get-Content $uiFile -Raw).Trim()
    if ($uiUrl -notmatch '^(http://127\.0\.0\.1:\d+)/\?t=(.+)$') { Fail "unexpected UI url: $uiUrl" }
    $uiBase = $Matches[1]; $uiHdr = @{ 'X-Mpc-Token' = $Matches[2] }

    # 3. accept, enter the relay on the page, wait for connected
    $r = Invoke-Http 'POST' "$uiBase/api/accept" $uiHdr
    if ($r.Status -ne 200 -and $r.Status -ne 204) { Fail "accept returned $($r.Status): $($r.Body)" }
    $state = $r.Body | ConvertFrom-Json
    if (-not $state.NeedsRelay -or $state.Status -ne 'setup') { Fail "expected relay setup after accept, got: $($r.Body)" }
    $r = Invoke-Http 'POST' "$uiBase/api/relay" $uiHdr '{"url":"https://example.com"}'
    if ($r.Status -ne 400 -or $r.Body -notmatch 'Mpc relay') { Fail "non-relay URL expected 400, got $($r.Status): $($r.Body)" }
    $r = Invoke-Http 'POST' "$uiBase/api/relay" $uiHdr (@{ url = $relayUrl } | ConvertTo-Json -Compress)
    if ($r.Status -ne 200) { Fail "setting the relay returned $($r.Status): $($r.Body)" }
    Write-Output 'PASS relay entered on the control page'
    $state = $null
    for ($i = 0; $i -lt 60; $i++) {
        $r = Invoke-Http 'GET' "$uiBase/api/state" $uiHdr
        if ($r.Status -eq 200) {
            $state = $r.Body | ConvertFrom-Json
            if ($state.Status -eq 'connected') { break }
        }
        Start-Sleep -Seconds 1
    }
    if ($null -eq $state -or $state.Status -ne 'connected') { Fail "app never reached 'connected' (last: $($r.Body))" }
    $script:mcpUrl = $state.MCPURL
    $apiKey = $state.APIKey
    $deviceId = ($state.HeaderBaseURL.TrimEnd('/') -split '/')[-1]
    if ($deviceId -notmatch '^[0-9a-f]{24}$') { Fail "bad device id: $deviceId" }
    Write-Output "PASS app connected (device $deviceId)"

    # 4. MCP via inspector CLI
    $t = Invoke-Inspector @('--method', 'tools/list')
    $n = @(($t | ConvertFrom-Json).tools).Count
    if ($n -ne 13) { Fail "tools/list returned $n tools, expected 13" }
    Write-Output 'PASS MCP tools/list = 13 tools (inspector CLI)'

    $file = Join-Path $work ('e2e ' + [string][char]0x0131 + [string][char]0x011F + [string][char]0x00FC + '.txt')
    $t = Invoke-Inspector @('--method', 'tools/call', '--tool-name', 'write_file', '--tool-arg', "path=$file", '--tool-arg', 'content=merhaba')
    if (-not (Test-Path -LiteralPath $file)) { Fail "write_file did not create $file. Output: $t" }
    if ([System.IO.File]::ReadAllText($file, [System.Text.Encoding]::UTF8).Trim() -ne 'merhaba') { Fail 'file content on disk is not merhaba' }
    $t = Invoke-Inspector @('--method', 'tools/call', '--tool-name', 'read_file', '--tool-arg', "path=$file")
    if ((Get-ToolText $t) -notmatch 'merhaba') { Fail "read_file did not return merhaba: $t" }
    Write-Output 'PASS MCP write_file + read_file (Turkish path)'

    $t = Invoke-Inspector @('--method', 'tools/call', '--tool-name', 'run_command', '--tool-arg', 'command=Write-Output ok')
    $rc = Get-ToolText $t
    try { $rc = ($rc | ConvertFrom-Json).stdout } catch { }
    if (-not (@($rc -split '\r?\n') -contains 'ok')) { Fail "run_command stdout has no line exactly 'ok': $t" }
    Write-Output 'PASS MCP run_command'

    # 4b. OpenAPI via the /k/ URL
    $r = Invoke-Http 'GET' $state.OpenAPIURL
    if ($r.Status -ne 200) { Fail "OpenAPI GET expected 200, got $($r.Status)" }
    $paths = @(($r.Body | ConvertFrom-Json).paths.PSObject.Properties).Count
    if ($paths -ne 13) { Fail "OpenAPI has $paths paths, expected 13" }
    Write-Output 'PASS OpenAPI (/k/ form) 200, 13 paths'

    # 5. REST
    $rest = "$relayUrl/d/$deviceId/api/tools/system_info"
    $auth = @{ Authorization = "Bearer $apiKey" }
    $r = Invoke-Http 'POST' $rest $auth '{}'
    if ($r.Status -ne 200 -or $r.Body -notmatch '"result"') { Fail "REST system_info expected 200, got $($r.Status): $($r.Body)" }
    Write-Output 'PASS REST system_info 200'

    # 6. pause -> 423, resume -> 200
    $r = Invoke-Http 'POST' "$uiBase/api/pause" $uiHdr
    if ($r.Status -ne 200 -and $r.Status -ne 204) { Fail "pause returned $($r.Status)" }
    $r = Invoke-Http 'POST' $rest $auth '{}'
    if ($r.Status -ne 423 -or $r.Body -notmatch 'paused') { Fail "paused REST expected 423 paused, got $($r.Status): $($r.Body)" }
    Write-Output 'PASS paused -> 423'
    $r = Invoke-Http 'POST' "$uiBase/api/resume" $uiHdr
    if ($r.Status -ne 200 -and $r.Status -ne 204) { Fail "resume returned $($r.Status)" }
    $r = Invoke-Http 'POST' $rest $auth '{}'
    if ($r.Status -ne 200) { Fail "after resume expected 200, got $($r.Status): $($r.Body)" }
    Write-Output 'PASS resume -> 200'

    # 7. stop app -> 503 device_offline
    Stop-Tree $script:mpc
    $script:mpc = $null
    $got = $null
    for ($i = 0; $i -lt 30; $i++) {
        $r = Invoke-Http 'POST' $rest $auth '{}'
        if ($r.Status -eq 503 -and $r.Body -match 'device_offline') { $got = $r; break }
        Start-Sleep -Seconds 1
    }
    if ($null -eq $got -or $got.Body -notmatch 'device_offline') { Fail "offline REST expected 503 device_offline, got $($r.Status): $($r.Body)" }
    Write-Output 'PASS app stopped -> 503 device_offline'
}
catch {
    $script:failed = "$_"
}
finally {
    if ($null -ne $script:failed -and (Test-Path $wranglerLog)) {
        Write-Output '--- wrangler log (tail) ---'
        Get-Content $wranglerLog -Tail 25 -ErrorAction SilentlyContinue | ForEach-Object { Write-Output ($_ -replace '/k/[^/\s]+', '/k/<redacted>') }
    }
    Stop-Tree $script:mpc
    Stop-Tree $script:wrangler
    Start-Sleep -Milliseconds 500
    Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
}

if ($null -ne $script:failed) {
    Write-Output $script:failed
    exit 1
}
Write-Output 'E2E OK'
exit 0
