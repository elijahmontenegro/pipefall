# Installs pipefall on Windows from its GitHub releases, for an account where
# Claude Code can't load plugins:
#
#   irm https://github.com/elijahmontenegro/pipefall/releases/latest/download/install.ps1 | iex
#
# It downloads the release index, RELEASES, and checks its signature by
# pipefall's release key, which this script carries. It chooses a release
# from the index, downloads the binary for this machine, checks it against
# the index's SHA-256, and runs `pipefall install`. That puts the binary in
# pipefall's own folder (%USERPROFILE%\.claude\pipefall, or under
# CLAUDE_CONFIG_DIR), its hooks in your settings.json, its skill in your
# skills folder, and that folder on your user Path. Nothing else on the
# machine changes.
#
# $env:PIPEFALL_VERSION chooses the release: latest (the default), stable
# (the newest a week old or more), or a version such as 0.4.0, which is
# installed even over a newer one. A withdrawn release is never installed.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

# pipefall's release key, base64 of its 32 bytes, as internal/update/key.go
# carries it. Empty until the first release: until then this installs
# nothing.
$key = '0KAXHbLr9mn0KiOccq0N5cBR3YNYHLfhNiXj3HByoV0='

# Test-PipefallSignature checks an Ed25519 signature (RFC 8032) as Go's
# crypto/ed25519 does.
function Test-PipefallSignature([string]$KeyText, [byte[]]$Message, [byte[]]$Signature) {
    $pub = [Convert]::FromBase64String($KeyText)
    if ($pub.Length -ne 32 -or $Signature.Length -ne 64) { return $false }
    $prime = [System.Numerics.BigInteger]::Pow(2, 255) - 19
    $order = [System.Numerics.BigInteger]::Pow(2, 252) + [System.Numerics.BigInteger]::Parse('27742317777372353535851937790883648493')
    function PfMod($x) { $r = [System.Numerics.BigInteger]::Remainder($x, $prime); if ($r.Sign -lt 0) { $r = $r + $prime }; $r }
    function PfInv($x) { [System.Numerics.BigInteger]::ModPow($x, $prime - 2, $prime) }
    function PfFromLE([byte[]]$b) { New-Object System.Numerics.BigInteger (, [byte[]]($b + [byte[]]@(0))) }
    function PfToLE($n) {
        $b = $n.ToByteArray(); $out = New-Object byte[] 32
        [Array]::Copy($b, $out, [Math]::Min(32, $b.Length)); , $out
    }
    $curveD = PfMod ((PfMod ([System.Numerics.BigInteger]::Negate(121665))) * (PfInv ([System.Numerics.BigInteger]121666)))
    $curveD2 = PfMod ($curveD * 2)
    $sqrtM1 = [System.Numerics.BigInteger]::ModPow(2, [System.Numerics.BigInteger]::Divide($prime - 1, 4), $prime)
    function PfDecode([byte[]]$s) {
        $b = [byte[]]$s.Clone(); $sign = ($b[31] -shr 7) -band 1; $b[31] = $b[31] -band 0x7f
        $y = PfFromLE $b
        if ($y -ge $prime) { return $null }
        $y2 = PfMod ($y * $y)
        $x2 = PfMod ((PfMod ($y2 - 1)) * (PfInv (PfMod ($curveD * $y2 + 1))))
        $x = [System.Numerics.BigInteger]::ModPow($x2, [System.Numerics.BigInteger]::Divide($prime + 3, 8), $prime)
        if (-not (PfMod ($x * $x - $x2)).IsZero) { $x = PfMod ($x * $sqrtM1) }
        if (-not (PfMod ($x * $x - $x2)).IsZero) { return $null }
        if ($x.IsZero -and $sign -eq 1) { return $null }
        if ([int](-not $x.IsEven) -ne $sign) { $x = $prime - $x }
        , @($x, $y, [System.Numerics.BigInteger]::One, (PfMod ($x * $y)))
    }
    function PfAdd($one, $two) {
        $ea = PfMod ((PfMod ($one[1] - $one[0])) * (PfMod ($two[1] - $two[0])))
        $eb = PfMod (($one[1] + $one[0]) * ($two[1] + $two[0]))
        $ec = PfMod ((PfMod ($one[3] * $curveD2)) * $two[3])
        $ed = PfMod ($one[2] * 2 * $two[2])
        $ee = PfMod ($eb - $ea); $ef = PfMod ($ed - $ec); $eg = PfMod ($ed + $ec); $eh = PfMod ($eb + $ea)
        , @((PfMod ($ee * $ef)), (PfMod ($eg * $eh)), (PfMod ($ef * $eg)), (PfMod ($ee * $eh)))
    }
    function PfMul($scalar, $point) {
        $acc = @([System.Numerics.BigInteger]::Zero, [System.Numerics.BigInteger]::One, [System.Numerics.BigInteger]::One, [System.Numerics.BigInteger]::Zero)
        $kb = $scalar.ToByteArray()
        for ($n = $kb.Length - 1; $n -ge 0; $n--) {
            for ($bit = 7; $bit -ge 0; $bit--) {
                $acc = PfAdd $acc $acc
                if (($kb[$n] -shr $bit) -band 1) { $acc = PfAdd $acc $point }
            }
        }
        , $acc
    }
    function PfEncode($point) {
        $zi = PfInv $point[2]
        $x = PfMod ($point[0] * $zi); $out = PfToLE (PfMod ($point[1] * $zi))
        if (-not $x.IsEven) { $out[31] = $out[31] -bor 0x80 }
        , $out
    }
    $basePoint = PfDecode (PfToLE (PfMod (4 * (PfInv ([System.Numerics.BigInteger]5)))))
    $keyPoint = PfDecode $pub
    if ($null -eq $keyPoint) { return $false }
    $sigR = [byte[]]$Signature[0..31]
    $sigS = PfFromLE ([byte[]]$Signature[32..63])
    if ($sigS -ge $order) { return $false }
    $hash = [System.Security.Cryptography.SHA512]::Create().ComputeHash([byte[]]($sigR + $pub + $Message))
    $k = [System.Numerics.BigInteger]::Remainder((PfFromLE $hash), $order)
    $negKey = @((PfMod (0 - $keyPoint[0])), $keyPoint[1], $keyPoint[2], (PfMod (0 - $keyPoint[3])))
    $check = PfEncode (PfAdd (PfMul $sigS $basePoint) (PfMul $k $negKey))
    return [Convert]::ToBase64String($check) -eq [Convert]::ToBase64String($sigR)
}

# Get-PipefallVersionOrder is a version as text that sorts as versions do:
# MAJOR.MINOR.PATCH, a prerelease before its release.
function Get-PipefallVersionOrder([string]$Version) {
    $core, $pre = $Version -split '-', 2
    $n = $core -split '\.'
    $tail = if ($pre) { '!' + $pre } else { '~' }
    '{0:D9}.{1:D9}.{2:D9}{3}' -f [int]$n[0], [int]$n[1], [int]$n[2], $tail
}

$base = if ($env:PIPEFALL_RELEASES) { $env:PIPEFALL_RELEASES.TrimEnd('/') } else { 'https://github.com/elijahmontenegro/pipefall/releases' }
$want = if ($env:PIPEFALL_VERSION) { $env:PIPEFALL_VERSION.TrimStart('v') } else { 'latest' }
if (-not $key) {
    throw "pipefall: this installer carries no release key yet, so it can't check a release's signature, and installs nothing"
}
$arm = ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') -or ($env:PROCESSOR_ARCHITEW6432 -eq 'ARM64')
$file = if ($arm) { 'pipefall-windows-arm64.exe' } else { 'pipefall.exe' }
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$tmp = Join-Path ([IO.Path]::GetTempPath()) ('pipefall-' + [guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    $index = Join-Path $tmp 'RELEASES'
    $sig = Join-Path $tmp 'RELEASES.sig'
    Invoke-WebRequest -UseBasicParsing -Uri "$base/latest/download/RELEASES" -OutFile $index
    Invoke-WebRequest -UseBasicParsing -Uri "$base/latest/download/RELEASES.sig" -OutFile $sig
    if (-not (Test-PipefallSignature $key ([IO.File]::ReadAllBytes($index)) ([IO.File]::ReadAllBytes($sig)))) {
        throw "pipefall: the release index isn't signed with pipefall's release key"
    }
    $lines = [IO.File]::ReadAllText($index) -split "`n"
    if ($lines[0] -ne 'pipefall releases 1') { throw "pipefall: the release index is in a form this installer doesn't read" }
    $published = @{}; $withdrawn = @{}; $sums = @{}
    foreach ($line in $lines) {
        $f = -split $line
        if ($f.Count -ge 3 -and $f[0] -eq 'release') {
            $published[$f[1]] = [long]$f[2]
            $withdrawn[$f[1]] = ($f.Count -ge 4 -and $f[3] -eq 'withdrawn')
        } elseif ($f.Count -ge 4 -and $f[0] -eq 'file' -and $f[2] -eq $file) {
            $sums[$f[1]] = $f[3]
        }
    }
    # The release: newest, newest a week old, or the one asked for; never one
    # withdrawn, nor one without a binary for this machine.
    $version = $null
    if ($want -eq 'latest' -or $want -eq 'stable') {
        $now = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
        $version = @($published.Keys | Where-Object {
                -not $withdrawn[$_] -and $sums.ContainsKey($_) -and ($want -ne 'stable' -or $now - $published[$_] -ge 604800)
            } | Sort-Object { Get-PipefallVersionOrder $_ }) | Select-Object -Last 1
    } elseif ($sums.ContainsKey($want) -and $published.ContainsKey($want) -and -not $withdrawn[$want]) {
        $version = $want
    }
    if (-not $version) { throw "pipefall: the release index has no release $want for this machine, or it is withdrawn" }

    $exe = Join-Path $tmp $file
    Invoke-WebRequest -UseBasicParsing -Uri "$base/download/v$version/$file" -OutFile $exe
    # SHA-256 by .NET itself: Windows PowerShell's Get-FileHash is a script
    # function that doesn't load when PowerShell 7's modules come first on
    # PSModulePath, as they do when pwsh starts this.
    $digest = [System.Security.Cryptography.SHA256]::Create().ComputeHash([IO.File]::ReadAllBytes($exe))
    $got = [BitConverter]::ToString($digest).Replace('-', '').ToLowerInvariant()
    if ($got -ne $sums[$version]) { throw "pipefall: $file of $version doesn't match the release index's checksum" }
    if ($want -eq 'latest' -or $want -eq 'stable') { & $exe install } else { & $exe install --exact }
    if ($LASTEXITCODE -ne 0) { throw 'pipefall: the install failed' }
} finally {
    Remove-Item -Recurse -Force -Path $tmp -ErrorAction SilentlyContinue
}
