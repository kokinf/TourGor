Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
# Выполняет команду Docker и проверяет код завершения
function Invoke-DockerChecked {
    param([string[]]$Arguments)
    $result = & docker @Arguments
    if ($LASTEXITCODE -ne 0) { throw 'Docker backup/restore operation failed' }
    return $result
}
# Проверяет и открывает защищённый каталог копий
function Resolve-BackupRoot {
    param([string]$Path)
    $root = [IO.Path]::GetFullPath($Path)
    if ($root -eq [IO.Path]::GetPathRoot($root)) { throw 'Filesystem root cannot be a backup directory' }
    [IO.Directory]::CreateDirectory($root) | Out-Null
    if ((Get-Item -LiteralPath $root).LinkType) { throw 'Backup root cannot be a symbolic link or junction' }
    if ($IsWindows) {
        $identity = [Security.Principal.WindowsIdentity]::GetCurrent().Name
        & icacls $root /inheritance:r /grant:r "${identity}:(OI)(CI)F" | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Cannot restrict backup directory ACL' }
    }
    else { [IO.File]::SetUnixFileMode($root, [IO.UnixFileMode]::UserRead -bor [IO.UnixFileMode]::UserWrite -bor [IO.UnixFileMode]::UserExecute) }
    return $root
}
# Проверяет допустимое имя резервной копии
function Assert-BackupName {
    param([string]$Name)
    if ($Name -notmatch '^tourgor-\d{8}T\d{6}Z-[a-f0-9]{32}$') { throw 'Invalid backup identifier' }
}
# Читает и проверяет описание резервной копии
function Read-BackupManifest {
    param([string]$Directory)
    $manifest = Get-Content -LiteralPath (Join-Path $Directory 'manifest.json') -Raw | ConvertFrom-Json
    Assert-BackupName $manifest.id
    if ($manifest.kind -ne 'tourgor-offline-backup' -or $manifest.version -ne 1 -or (Split-Path $Directory -Leaf) -ne $manifest.id) { throw 'Unknown backup manifest' }
    foreach ($name in @('database.dump', 'documents.tar')) {
        $expected = $manifest.sha256.$name
        if ($expected -notmatch '^[A-Fa-f0-9]{64}$' -or (Get-FileHash -LiteralPath (Join-Path $Directory $name) -Algorithm SHA256).Hash -ne $expected) { throw 'Backup checksum mismatch' }
    }
    return $manifest
}
# Определяет копии для сохранения при ротации
function Get-BackupRetention {
    param([object[]]$Manifests, [int]$Daily = 7, [int]$Weekly = 4)
    if ($Daily -lt 1 -or $Weekly -lt 1) { throw 'Invalid backup retention' }
    $keep = [Collections.Generic.HashSet[string]]::new()
    $days = [Collections.Generic.HashSet[string]]::new()
    $weeks = [Collections.Generic.HashSet[string]]::new()
    foreach ($item in @($Manifests | Sort-Object created_at -Descending)) {
        $date = [DateTimeOffset]::Parse($item.created_at).UtcDateTime
        $day = $date.ToString('yyyy-MM-dd')
        $week = '{0:D4}-{1:D2}' -f [Globalization.ISOWeek]::GetYear($date), [Globalization.ISOWeek]::GetWeekOfYear($date)
        if ($days.Count -lt $Daily -and $days.Add($day)) { [void]$keep.Add($item.id) }
        if ($weeks.Count -lt $Weekly -and $weeks.Add($week)) { [void]$keep.Add($item.id) }
    }
    return , $keep
}
# Удаляет только проверенные устаревшие копии
function Remove-ExpiredBackups {
    param([string]$Root, [int]$Daily = 7, [int]$Weekly = 4)
    $manifests = @()
    foreach ($directory in Get-ChildItem -LiteralPath $Root -Directory) {
        if ($directory.Name -notmatch '^tourgor-\d{8}T\d{6}Z-[a-f0-9]{32}$' -or $directory.LinkType) { continue }
        try { $manifests += Read-BackupManifest $directory.FullName } catch { continue }
    }
    $keep = Get-BackupRetention $manifests $Daily $Weekly
    foreach ($manifest in $manifests) {
        if ($keep.Contains($manifest.id)) { continue }
        $directory = [IO.Path]::GetFullPath((Join-Path $Root $manifest.id))
        if ([IO.Path]::GetDirectoryName($directory) -ne [IO.Path]::GetFullPath($Root)) { throw 'Backup path escaped root' }
        $entries = @(Get-ChildItem -LiteralPath $directory -Force)
        if (@($entries | Where-Object { $_.PSIsContainer -or $_.LinkType -or $_.Name -notin @('database.dump', 'documents.tar', 'manifest.json') }).Count) { continue }
        foreach ($entry in $entries) { Remove-Item -LiteralPath $entry.FullName }
        Remove-Item -LiteralPath $directory
    }
}
