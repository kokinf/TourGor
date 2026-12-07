[CmdletBinding(SupportsShouldProcess)]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-z0-9][a-z0-9_-]+$')][string]$Project,
    [string]$ComposeFile = (Join-Path $PSScriptRoot '../docker-compose.yml'),
    [string]$BackupRoot = (Join-Path $PSScriptRoot '../backups/managed'),
    [ValidatePattern('^([01]\d|2[0-3]):[0-5]\d$')][string]$DailyAt = '03:00'
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
if (!$IsWindows) { throw 'Use the documented cron schedule on Linux' }
$name = "TourGor-Backup-$Project"
if ($WhatIfPreference) { [void]$PSCmdlet.ShouldProcess($name,"Register daily offline backup at $DailyAt local Windows time; app briefly stops"); return }
if (Get-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue) { throw 'Task already exists; inspect it before replacement' }
$script = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot 'backup.ps1'))
$compose = [IO.Path]::GetFullPath($ComposeFile)
$root = [IO.Path]::GetFullPath($BackupRoot)
$arguments = '-NoProfile -File "{0}" -Project "{1}" -ComposeFile "{2}" -BackupRoot "{3}"' -f $script,$Project,$compose,$root
$action = New-ScheduledTaskAction -Execute (Get-Command pwsh).Source -Argument $arguments -WorkingDirectory ([IO.Path]::GetDirectoryName($compose))
$trigger = New-ScheduledTaskTrigger -Daily -At $DailyAt
$settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 30) -MultipleInstances IgnoreNew
$principal = New-ScheduledTaskPrincipal -UserId ([Security.Principal.WindowsIdentity]::GetCurrent().Name) -LogonType Interactive -RunLevel Limited
if ($PSCmdlet.ShouldProcess($name,"Register daily offline backup at $DailyAt local Windows time; app briefly stops")) {
    Register-ScheduledTask -TaskName $name -Action $action -Trigger $trigger -Settings $settings -Principal $principal -Description "TourGor offline backup, project $Project; database and documents; requires running Docker and logged-in operator" | Out-Null
}
