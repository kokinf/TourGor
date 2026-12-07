param(
    [Parameter(Mandatory)][string]$BackupDirectory,
    [Parameter(Mandatory)][ValidatePattern('^[a-z0-9][a-z0-9_-]+$')][string]$TargetProject,
    [string]$ComposeFile = (Join-Path $PSScriptRoot '../docker-compose.yml')
)
. (Join-Path $PSScriptRoot 'backup-common.ps1')
$directory = [IO.Path]::GetFullPath($BackupDirectory)
$manifest = Read-BackupManifest $directory
if ($TargetProject -eq $manifest.source_project) { throw 'Restore must use a separate project' }
$compose = @('compose','-f',[IO.Path]::GetFullPath($ComposeFile),'-p',$TargetProject)
$started = [DateTimeOffset]::UtcNow
Invoke-DockerChecked ($compose + @('up','-d','db')) | Out-Null
Invoke-DockerChecked ($compose + @('create','app')) | Out-Null
$app = (Invoke-DockerChecked ($compose + @('ps','-a','-q','app')) | Out-String).Trim()
$db = (Invoke-DockerChecked ($compose + @('ps','-a','-q','db')) | Out-String).Trim()
if (!$app -or !$db -or $app -match '\s' -or $db -match '\s') { throw 'Expected one target app and database' }
if ((Invoke-DockerChecked @('inspect','--format','{{.State.Running}}',$app)) -ne 'false') { throw 'Target app must be stopped before restore' }
$image = (Invoke-DockerChecked @('inspect','--format','{{.Config.Image}}',$db) | Out-String).Trim()
$appImage = (Invoke-DockerChecked @('inspect','--format','{{.Config.Image}}',$app) | Out-String).Trim()
$imageID = (Invoke-DockerChecked @('image','inspect','--format','{{.Id}}',$appImage) | Out-String).Trim()
if ($imageID -ne $manifest.source_app_image_id) { throw 'Use the same application image as the snapshot before restoring' }
$volume = (Invoke-DockerChecked @('inspect','--format','{{range .Mounts}}{{if eq .Destination "/data/documents"}}{{.Name}}{{end}}{{end}}',$app) | Out-String).Trim()
if (!$volume -or $volume -notmatch '^[a-zA-Z0-9_.-]+$') { throw 'Expected named target documents volume' }
$user = $manifest.database_user; $name = $manifest.database_name
if ($user -notmatch '^[a-zA-Z0-9_]+$' -or $name -notmatch '^[a-zA-Z0-9_]+$') { throw 'Invalid database identity in manifest' }
for ($attempt=0; $attempt -lt 30; $attempt++) {
    & docker exec $db pg_isready -h 127.0.0.1 -U $user -d $name *> $null
    if ($LASTEXITCODE -eq 0) { break }
    if ($attempt -eq 29) { throw 'Target database not ready' }
    Start-Sleep -Seconds 1
}
$count = (Invoke-DockerChecked @('exec',$db,'psql','-U',$user,'-d',$name,'-Atc',"SELECT count(*) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog','information_schema')") | Out-String).Trim()
if ($count -ne '0') { throw 'Target database is not empty; restore refuses to overwrite data' }
$entries = @(Invoke-DockerChecked @('run','--rm','--network','none','--mount',"type=volume,source=$volume,target=/data,readonly",$image,'sh','-ec','find /data -mindepth 1 -print -quit'))
if ($entries.Count) { throw 'Target documents volume is not empty' }
$archiveEntries = @(Invoke-DockerChecked @('run','--rm','--network','none','--mount',"type=bind,source=$directory,target=/backup,readonly",$image,'tar','-tf','/backup/documents.tar'))
foreach ($entry in $archiveEntries) { if ($entry -ne './' -and $entry -notmatch '^\./(\.tmp_)?[a-f0-9-]{36}$') { throw 'Unsafe document archive entry' } }
$archiveTypes = @(Invoke-DockerChecked @('run','--rm','--network','none','--mount',"type=bind,source=$directory,target=/backup,readonly",$image,'tar','-tvf','/backup/documents.tar'))
foreach ($entry in $archiveTypes) { if (!$entry.StartsWith('-') -and !($entry.StartsWith('d') -and $entry.EndsWith(' ./'))) { throw 'Links and nested directories are forbidden in backup' } }
$uid = (Invoke-DockerChecked @('run','--rm','--network','none',$appImage,'id','-u') | Out-String).Trim()
$gid = (Invoke-DockerChecked @('run','--rm','--network','none',$appImage,'id','-g') | Out-String).Trim()
if ($uid -notmatch '^\d+$' -or $gid -notmatch '^\d+$' -or $uid -eq '0') { throw 'Expected non-root runtime identity' }
$temp = '/tmp/' + $manifest.id + '.restore.dump'
try {
    Invoke-DockerChecked @('cp',(Join-Path $directory 'database.dump'),"${db}:$temp") | Out-Null
    Invoke-DockerChecked @('exec',$db,'pg_restore','--exit-on-error','--single-transaction','--no-owner','--no-acl','-U',$user,'-d',$name,$temp) | Out-Null
    Invoke-DockerChecked @('run','--rm','--network','none','--mount',"type=volume,source=$volume,target=/data",'--mount',"type=bind,source=$directory,target=/backup,readonly",$image,'sh','-ec',"tar --no-same-owner --no-same-permissions -xf /backup/documents.tar -C /data; chown -R ${uid}:$gid /data") | Out-Null
    $inventory = @(Invoke-DockerChecked @('run','--rm','--network','none','--mount',"type=volume,source=$volume,target=/data,readonly",$image,'sh','-ec','find /data -mindepth 1 -maxdepth 1 -type f -exec sha256sum {} \;'))
    if ((@($manifest.files | Sort-Object) -join "`n") -cne (@($inventory | Sort-Object) -join "`n")) { throw 'Restored files differ from manifest' }
    if ($manifest.PSObject.Properties.Name -contains 'counts') {
        $counts = (Invoke-DockerChecked @('exec',$db,'psql','-U',$user,'-d',$name,'-Atc',"SELECT json_build_object('users',(SELECT count(*) FROM users),'tours',(SELECT count(*) FROM tours),'departures',(SELECT count(*) FROM tour_departures),'bookings',(SELECT count(*) FROM bookings),'passengers',(SELECT count(*) FROM passengers),'documents',(SELECT count(*) FROM documents))") | Out-String).Trim() | ConvertFrom-Json
        foreach ($property in $manifest.counts.PSObject.Properties) { if ($counts.($property.Name) -ne $property.Value) { throw 'Restored row counts differ from snapshot' } }
    }
    [ordered]@{ok=$true;backup_id=$manifest.id;target_project=$TargetProject;duration_seconds=([DateTimeOffset]::UtcNow-$started).TotalSeconds;completed_at=[DateTimeOffset]::UtcNow.ToString('o')} | ConvertTo-Json | Set-Content -LiteralPath (Join-Path ([IO.Path]::GetDirectoryName($directory)) ($manifest.id+'.restore.json')) -Encoding utf8
    Write-Output 'Restore verified. Target app remains stopped; start it and verify readiness/smoke before routing traffic.'
} finally { Invoke-DockerChecked @('exec',$db,'rm','-f',$temp) | Out-Null }
