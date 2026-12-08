# HPF-Reader 构建产物的完整性标签保护（由 build-client.ps1 / build-all.ps1 dot-source）
#
# 背景（2026-12-07 实测）：工作区目录带有 DSH Windows 沙箱留下的 Low 完整性标签
# （icacls <工作区> 能看到 "Mandatory Label\Low Mandatory Level:(OI)(CI)(NW)"，可继承）。
# 在工作区里构建出的 exe 会继承这个标签，而 Windows 规定
#     进程完整性级别 = min(用户令牌级别, exe 文件上的标签)
# 于是以这些 exe 启动的进程是 Low 完整性，无权写入 %AppData%：WebView2 建不了数据目录，
# 客户端在创建 Controller 时失败并直接退出——表现为"双击没反应、没有任何窗口"。
# 服务端 exe 同理写不了日志和数据。
#
# 处理：
#   1) 构建前（Assert-BuilderIntegrity）：如果本 PowerShell 自己就是 Low 完整性（沙箱内的会话），
#      立即失败——Low 完整性进程既造不出能正常启动的 exe，也无权把标签改回 Medium。
#   2) 构建后（Set-ArtifactIntegrityMedium）：把每个交付 exe 的 Low/Untrusted 标签提到 Medium 并校验。
#
# 标签是文件系统元数据，不改文件内容（SHA-256 不变）。
# 这里只碰构建脚本自己刚产出的那几个文件，不修改工作区目录的权限。

# 完整性级别 RID：0x1000=Low、0x2000=Medium、0x3000=High、0x4000=System。
$script:MediumIntegrityRid = 0x2000

function Get-ProcessIntegrityRid {
    # whoami 的组列表里有一行带完整性级别 SID（S-1-16-<RID>），SID 与系统语言无关。
    # 取不到时返回 -1（未知）。
    $previous = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $lines = & whoami.exe /groups 2>$null
    } finally {
        $ErrorActionPreference = $previous
    }
    foreach ($line in @($lines)) {
        if ("$line" -match 'S-1-16-(\d+)') { return [int]$Matches[1] }
    }
    return -1
}

function Assert-BuilderIntegrity {
    $rid = Get-ProcessIntegrityRid
    if ($rid -lt 0) {
        Write-Host "  [..] 无法确定当前进程的完整性级别，跳过沙箱检查" -ForegroundColor DarkGray
        return
    }
    if ($rid -lt $script:MediumIntegrityRid) {
        throw @"
当前 PowerShell 以低完整性级别运行（S-1-16-$rid），说明本会话在沙箱内。
在沙箱里构建出的 exe 会带上沙箱的低完整性标签：以它启动的进程无权写入 %AppData%，
WebView2 建不了数据目录，双击后没有任何窗口就退出（启动日志也写不出来）。
低完整性进程也无法把标签改回 Medium。
请在完全权限（非沙箱）会话中重新运行本脚本。
"@
    }
}

function Get-ArtifactIntegrityLevel {
    param(
        [Parameter(Mandatory = $true)][string]$Path
    )
    # icacls 的输出形如 "Mandatory Label\Low Mandatory Level:(I)(NW)"。
    # 没有标签行的文件按 Medium 对待（Windows 的默认行为，也是普通目录里文件的状态）。
    # icacls 自己失败时返回 'Unknown'。
    $previous = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $text = (& icacls.exe $Path 2>$null) -join "`n"
        $code = $LASTEXITCODE
    } finally {
        $ErrorActionPreference = $previous
    }
    if ($code -ne 0) { return 'Unknown' }
    if ($text -match '\\(Untrusted|Low|Medium|High|System) Mandatory Level') { return $Matches[1] }
    return 'Medium'
}

function Set-ArtifactIntegrityMedium {
    param(
        [Parameter(Mandatory = $true)][string]$Path,
        [Parameter(Mandatory = $true)][string]$Label
    )
    $before = Get-ArtifactIntegrityLevel -Path $Path
    if ($before -eq 'Low' -or $before -eq 'Untrusted') {
        $previous = $ErrorActionPreference
        $ErrorActionPreference = 'Continue'
        try {
            $out = & icacls.exe $Path /setintegritylevel M 2>&1
            $code = $LASTEXITCODE
        } finally {
            $ErrorActionPreference = $previous
        }
        if ($code -ne 0) {
            throw @"
无法把 $Label 的完整性标签从 $before 提到 Medium（$Path）：
$($out -join ' ')
带 Low 标签的 exe 启动后无权写入 %AppData%，WebView2 会直接失败、不出现窗口，所以不能把它当作有效产物交付。
"@
        }
        Write-Host "  [OK] ${Label}: integrity label $before -> Medium" -ForegroundColor Green
    }
    $after = Get-ArtifactIntegrityLevel -Path $Path
    if ($after -ne 'Medium' -and $after -ne 'High' -and $after -ne 'System') {
        throw "$Label 的完整性标签为 '$after'（$Path）。带 Low/Untrusted 标签的 exe 启动后无权写入 %AppData%，WebView2 会直接失败、不出现窗口；标签读不出来（Unknown）同样不能当作有效产物交付。"
    }
}
