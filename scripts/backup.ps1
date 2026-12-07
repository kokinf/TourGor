param(
    [Parameter(Mandatory)][ValidatePattern('^[a-z0-9][a-z0-9_-]+$')][string]$Project,
    [string]$ComposeFile = (Join-Path $PSScriptRoot '../docker-compose.yml'),
    [string]$BackupRoot = (Join-Path $PSScriptRoot '../backups/managed'),
    [ValidatePattern('^[a-zA-Z0-9_]+$')][string]$DbUser = 'tourgor',
    [ValidatePattern('^[a-zA-Z0-9_]+$')][string]$DbName = 'tourgor',
    [int]$Daily = 7, [int]$Weekly = 4
)
. (Join-Path $PSScriptRoot 'backup-common.ps1')
$root = Resolve-BackupRoot $BackupRoot
$lock = [IO.File]::Open((Join-Path $root '.backup.lock'), 'OpenOrCreate', 'ReadWrite', 'None')
$compose = @('compose','-f',[IO.Path]::GetFullPath($ComposeFile),'-p',$Project)
$id = 'tourgor-' + [DateTime]::UtcNow.ToString('yyyyMMddTHHmmssZ') + '-' + [Guid]::NewGuid().ToString('N')
$directory = Join-Path $root $id
$restart = $false; $app = $null; $db = $null; $temp = "/tmp/$id.dump"
$started = [DateTimeOffset]::UtcNow
$verified = $false
try {
    $app = (Invoke-DockerChecked ($compose + @('ps','-a','-q','app')) | Out-String).Trim()
    $db = (Invoke-DockerChecked ($compose + @('ps','-a','-q','db')) | Out-String).Trim()
    if (!$app -or !$db -or $app -match '\s' -or $db -match '\s') { throw 'Expected exactly one app and database container' }
    $restart = (Invoke-DockerChecked @('inspect','--format','{{.State.Running}}',$app)) -eq 'true'
    if ($restart) { Invoke-DockerChecked ($compose + @('stop','-t','20','app')) | Out-Null }
    if ((Invoke-DockerChecked @('inspect','--format','{{.State.Running}}',$app)) -ne 'false') { throw 'Application did not stop; snapshot forbidden' }
    $volume = (Invoke-DockerChecked @('inspect','--format','{{range .Mounts}}{{if eq .Destination "/data/documents"}}{{.Name}}{{end}}{{end}}',$app) | Out-String).Trim()
    if (!$volume -or $volume -notmatch '^[a-zA-Z0-9_.-]+$') { throw 'Expected named private documents volume' }
    $image = (Invoke-DockerChecked @('inspect','--format','{{.Config.Image}}',$db) | Out-String).Trim()
    [IO.Directory]::CreateDirectory($directory) | Out-Null
    Invoke-DockerChecked @('exec',$db,'pg_dump','-U',$DbUser,'-d',$DbName,'-Fc','-f',$temp) | Out-Null
    Invoke-DockerChecked @('cp',"${db}:$temp",(Join-Path $directory 'database.dump')) | Out-Null
    $inventory = @(Invoke-DockerChecked @('run','--rm','--network','none','--mount',"type=volume,source=$volume,target=/data,readonly",$image,'sh','-ec','find /data -mindepth 1 -maxdepth 1 -type f -exec sha256sum {} \;'))
    foreach ($line in $inventory) { if ($line -notmatch '^[a-f0-9]{64}  /data/(\.tmp_)?[a-f0-9-]{36}$') { throw 'Unexpected private storage entry' } }
    $activeKeys = @(Invoke-DockerChecked @('exec',$db,'psql','-U',$DbUser,'-d',$DbName,'-Atc',"SELECT storage_key FROM documents WHERE state='active' ORDER BY storage_key"))
    foreach ($key in $activeKeys) { if ($key -notmatch '^[a-f0-9-]{36}$' -or !@($inventory | Where-Object { $_.EndsWith('/data/'+$key) }).Count) { throw 'Active document is missing from storage; snapshot is incomplete' } }
    $counts = (Invoke-DockerChecked @('exec',$db,'psql','-U',$DbUser,'-d',$DbName,'-Atc',"SELECT json_build_object('users',(SELECT count(*) FROM users),'tours',(SELECT count(*) FROM tours),'departures',(SELECT count(*) FROM tour_departures),'bookings',(SELECT count(*) FROM bookings),'passengers',(SELECT count(*) FROM passengers),'documents',(SELECT count(*) FROM documents))") | Out-String).Trim() | ConvertFrom-Json
    Invoke-DockerChecked @('run','--rm','--network','none','--mount',"type=volume,source=$volume,target=/data,readonly",'--mount',"type=bind,source=$directory,target=/backup",$image,'sh','-ec','test -z "$(find /data -mindepth 1 ! -type f -print -quit)"; tar -cf /backup/documents.tar -C /data .') | Out-Null
    $hashes = @{}; foreach ($name in @('database.dump','documents.tar')) { $hashes[$name] = (Get-FileHash -LiteralPath (Join-Path $directory $name) -Algorithm SHA256).Hash }
    $appImageID = (Invoke-DockerChecked @('inspect','--format','{{.Image}}',$app) | Out-String).Trim()
    [ordered]@{kind='tourgor-offline-backup';version=1;id=$id;source_project=$Project;source_app_image_id=$appImageID;created_at=$started.ToString('o');duration_seconds=([DateTimeOffset]::UtcNow-$started).TotalSeconds;database_user=$DbUser;database_name=$DbName;counts=$counts;sha256=$hashes;files=$inventory} | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath (Join-Path $directory 'manifest.json') -Encoding utf8
    [void](Read-BackupManifest $directory)
    $verified = $true
    Remove-ExpiredBackups $root $Daily $Weekly
    [ordered]@{ok=$true;backup_id=$id;completed_at=[DateTimeOffset]::UtcNow.ToString('o')} | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $root 'last-backup.json') -Encoding utf8
    Write-Output "Verified backup: $id"
} catch {
    if (!$verified -and [IO.Directory]::Exists($directory)) {
        foreach ($name in @('database.dump','documents.tar','manifest.json')) { Remove-Item -LiteralPath (Join-Path $directory $name) -ErrorAction SilentlyContinue }
        if (@(Get-ChildItem -LiteralPath $directory -Force).Count -eq 0) { Remove-Item -LiteralPath $directory }
    }
    [ordered]@{ok=$false;completed_at=[DateTimeOffset]::UtcNow.ToString('o');error_code='backup_failed'} | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $root 'last-backup.json') -Encoding utf8
    throw
} finally {
    if ($db) { try { Invoke-DockerChecked @('exec',$db,'rm','-f',$temp) | Out-Null } catch { Write-Warning 'Temporary database dump cleanup failed' } }
    if ($app -and (Test-Path -LiteralPath (Join-Path $root 'last-backup.json'))) {
        try {
            $opsVolume = (Invoke-DockerChecked @('inspect','--format','{{range .Mounts}}{{if eq .Destination "/data/operations"}}{{.Name}}{{end}}{{end}}',$app) | Out-String).Trim()
            if ($opsVolume -match '^[a-zA-Z0-9_.-]+$') {
                $statusFile = Join-Path $root 'last-backup.json'
                Invoke-DockerChecked @('run','--rm','--network','none','--mount',"type=volume,source=$opsVolume,target=/ops",'--mount',"type=bind,source=$statusFile,target=/status.json,readonly",$image,'sh','-ec','cp /status.json /ops/last-backup.json; chmod 644 /ops/last-backup.json') | Out-Null
            }
        } catch { Write-Warning 'Backup result could not be published to private operations volume' }
    }
    if ($restart) { Invoke-DockerChecked ($compose + @('start','app')) | Out-Null }
    $lock.Dispose()
}
