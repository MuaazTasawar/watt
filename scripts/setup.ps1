# Creates .env, or fills in what is missing. Values that are set are kept.
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot
$path = Join-Path $root '.env'
if (-not (Test-Path $path)) { Copy-Item (Join-Path $root '.env.example') $path }

$text = [IO.File]::ReadAllText($path)
$rng = [Security.Cryptography.RandomNumberGenerator]::Create()
foreach ($name in 'WATT_JWT_SECRET', 'WATT_SECRETS_KEY', 'WATT_DB_PASSWORD', 'WATT_MQTT_API_PASSWORD', 'WATT_MQTT_EDGE_PASSWORD') {
    if ($text -match "(?m)^$name=[^\r\n]") { continue }
    $bytes = New-Object byte[] 32
    $rng.GetBytes($bytes)
    $value = -join ($bytes | ForEach-Object { $_.ToString('x2') })
    if ($text -match "(?m)^$name=") { $text = $text -replace "(?m)^$name=", "$name=$value" }
    else { $text = $text.TrimEnd() + "`n$name=$value`n" }
    "generated $name"
}
# Without a byte order mark, which Docker Compose would read as part of a name.
[IO.File]::WriteAllText($path, $text, (New-Object Text.UTF8Encoding $false))
'.env is ready. Back up WATT_SECRETS_KEY: without it, every device needs a new key.'
