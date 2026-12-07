. (Join-Path $PSScriptRoot 'backup-common.ps1')
$entries = @(); for ($i=0; $i -lt 50; $i++) { $entries += [pscustomobject]@{id="snapshot-$i";created_at=[DateTimeOffset]::UtcNow.AddDays(-$i).ToString('o')} }
$keep = Get-BackupRetention $entries
foreach ($i in 0..6) { if (!$keep.Contains("snapshot-$i")) { throw 'Daily retention lost a recent snapshot' } }
if ($keep.Count -lt 7 -or $keep.Count -gt 11 -or $keep.Contains('snapshot-49')) { throw 'Weekly retention is not bounded' }
try { Assert-BackupName '../escape'; throw 'Unsafe backup name accepted' } catch { if ($_.Exception.Message -eq 'Unsafe backup name accepted') { throw } }
$root = Join-Path ([IO.Path]::GetTempPath()) ('tourgor-backup-test-'+[Guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($root) | Out-Null
try {
    $id = 'tourgor-20260101T000000Z-'+[Guid]::NewGuid().ToString('N'); $directory=Join-Path $root $id; [IO.Directory]::CreateDirectory($directory) | Out-Null
    Set-Content -LiteralPath (Join-Path $directory 'database.dump') -Value 'synthetic database'
    Set-Content -LiteralPath (Join-Path $directory 'documents.tar') -Value 'synthetic archive'
    $hashes=@{};foreach ($name in @('database.dump','documents.tar')) {$hashes[$name]=(Get-FileHash -LiteralPath (Join-Path $directory $name)).Hash}
    @{id=$id;kind='tourgor-offline-backup';version=1;created_at='2026-01-01T00:00:00Z';sha256=$hashes}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $directory 'manifest.json')
    [void](Read-BackupManifest $directory)
    Add-Content -LiteralPath (Join-Path $directory 'database.dump') -Value 'corruption'
    $rejected=$false;try { [void](Read-BackupManifest $directory) } catch { $rejected=$true }; if (!$rejected) {throw 'Corrupt backup accepted'}
} finally {
    foreach ($name in @('database.dump','documents.tar','manifest.json')) { Remove-Item -LiteralPath (Join-Path $directory $name) -ErrorAction SilentlyContinue }
    Remove-Item -LiteralPath $directory;Remove-Item -LiteralPath $root
}
Write-Output 'Backup retention/path/checksum checks passed.'
