# HPF-Reader 开发环境（本机已探测的确切路径）
# 用法:  . .\scripts\dev-env.ps1     (注意前面的点，表示在当前会话生效)
#
# 本机工具链安装在 E: 盘（尽量少占 C:）：
#   E:\Tools\nodejs   Node.js（常用 corepack pnpm 拉包）
#   E:\Tools\go       Go 工具链（GOTOOLCHAIN=auto）
#   E:\Tools\gopath   GOPATH / 模块缓存 / GOBIN(wails3.exe)
#   E:\Tools\gh       GitHub CLI
#   E:\Tools\gocache  Go 构建缓存       E:\Tools\npm-cache   npm 缓存
#   E:\Tools\corepack corepack 缓存     E:\Tools\pnpm-store  pnpm 存储
#   E:\Tools\gh-config gh 配置          E:\Tools\gradle-home Gradle 用户目录
#   E:\Tools\jdk21    JDK 21 (JAVA_HOME)  E:\Tools\Android\Sdk  Android SDK

# --- 本机工具链路径（仅当 E:\Tools 存在且非 GitHub Actions 时启用） ---
if (-not $env:GITHUB_ACTIONS -and (Test-Path -LiteralPath 'E:\Tools')) {
    $env:HPF_GO      = 'E:\Tools\go\bin'
    $env:HPF_GOBIN   = 'E:\Tools\gopath\bin'
    $env:HPF_WAILS3  = Join-Path $env:HPF_GOBIN 'wails3.exe'
    $env:HPF_NODE    = 'E:\Tools\nodejs'
    $env:HPF_GH      = 'E:\Tools\gh\bin'
    $env:HPF_JDK     = 'E:\Tools\jdk21'
    $env:HPF_ANDROID = 'E:\Tools\Android\Sdk'
    $env:HPF_NDK     = Join-Path $env:HPF_ANDROID 'ndk\26.3.11579264'
    $env:HPF_GRADLE  = 'E:\Tools\gradle-home'

    # Go 相关（构建缓存与模块缓存都在 E:）
    $env:GOROOT      = 'E:\Tools\go'
    $env:GOPATH      = 'E:\Tools\gopath'
    $env:GOBIN       = $env:HPF_GOBIN
    $env:GOCACHE     = 'E:\Tools\gocache'
    $env:GOTOOLCHAIN = 'auto'
    $env:GOPROXY     = 'https://goproxy.cn,direct'

    # Node / npm / corepack / pnpm（缓存都在 E:）
    $env:npm_config_cache  = 'E:\Tools\npm-cache'
    $env:COREPACK_HOME     = 'E:\Tools\corepack'
    $env:PNPM_HOME         = 'E:\Tools\pnpm-store'

    # GitHub CLI 配置（避免写进 C:\Users\...\AppData）
    $env:GH_CONFIG_DIR     = 'E:\Tools\gh-config'

    # JDK / Android / Gradle（都在 E:）
    $env:JAVA_HOME      = $env:HPF_JDK
    $env:ANDROID_HOME   = $env:HPF_ANDROID
    $env:ANDROID_SDK_ROOT = $env:HPF_ANDROID
    $env:ANDROID_NDK_HOME = $env:HPF_NDK
    $env:GRADLE_USER_HOME = $env:HPF_GRADLE

    # Git Bash 的 usr/bin 放到 PATH 前部：wails3 的 android 任务是 go-task 的 bash 脚本，
    # 需要 uname / ls / sed / sort 等 MSYS 命令（uname -s 返回 MSYS_NT-10.0 → HOST_TAG=windows-x86_64）。
    $env:PATH = ('C:\Program Files\Git\usr\bin;C:\Program Files\Git\bin;' +
        $env:HPF_GO + ';' + $env:HPF_GOBIN + ';' + $env:HPF_NODE + ';' + $env:HPF_GH + ';' +
        (Join-Path $env:HPF_JDK 'bin') + ';' +
        (Join-Path $env:HPF_ANDROID 'platform-tools') + ';' +
        (Join-Path $env:HPF_ANDROID 'cmdline-tools\latest\bin') + ';' +
        $env:PATH)
} else {
    $findDir = {
        param([string]$cmd)
        $c = Get-Command $cmd -ErrorAction SilentlyContinue
        if ($c) { Split-Path -Parent $c.Source } else { '' }
    }
    $env:HPF_GO     = & $findDir 'go'
    $env:HPF_NODE   = & $findDir 'node'
    $env:HPF_GH     = & $findDir 'gh'
    $w3 = Get-Command 'wails3' -ErrorAction SilentlyContinue
    if ($w3) {
        $env:HPF_WAILS3 = $w3.Source
        $env:HPF_GOBIN  = Split-Path -Parent $w3.Source
    }
}

function Write-EnvTool {
    param([string]$Label, [string]$Exe, [string]$VersionArg)
    if ($Exe -and (Test-Path -LiteralPath $Exe)) {
        $detail = "$Exe  ($(& $Exe $VersionArg))"
    } elseif ($Exe) {
        $detail = "$Exe  [本机未找到：走 PATH 上的同名工具，请自行安装]"
    } else {
        $detail = '[未设置：走 PATH 上的同名工具，请自行安装]'
    }
    Write-Host ("  {0,-8}: {1}" -f $Label, $detail)
}

Write-Host 'HPF-Reader env ready' -ForegroundColor Green
Write-EnvTool 'go' $(if ($env:HPF_GO) { Join-Path $env:HPF_GO 'go.exe' } else { '' }) 'version'
Write-EnvTool 'wails3' $env:HPF_WAILS3 'version'
Write-Host '  pnpm    : use  corepack pnpm <args>'
Write-EnvTool 'node' $(if ($env:HPF_NODE) { Join-Path $env:HPF_NODE 'node.exe' } else { '' }) '--version'
Write-EnvTool 'gh' $(if ($env:HPF_GH) { Join-Path $env:HPF_GH 'gh.exe' } else { '' }) '--version'
if ($env:HPF_JDK) {
    Write-EnvTool 'java' (Join-Path $env:HPF_JDK 'bin\java.exe') '--version'
}
if ($env:HPF_ANDROID) {
    Write-EnvTool 'adb' (Join-Path $env:HPF_ANDROID 'platform-tools\adb.exe') '--version'
    Write-EnvTool 'ndk' (Join-Path $env:HPF_NDK 'toolchains\llvm\prebuilt\windows-x86_64\bin\clang.exe') '--version'
}
Write-Host ('  android : ' + $env:ANDROID_HOME)
Write-Host ('  gradle  : ' + $env:GRADLE_USER_HOME)

# 常用:
#   服务端:   cd apps\server; go run ./cmd/api
#   客户端:   cd apps\client; & $env:HPF_WAILS3 dev
#   Android调试APK: cd apps\client; & $env:HPF_WAILS3 task android:build; & $env:HPF_WAILS3 task android:assemble:apk
#   容器:     docker compose -f deploy\docker-compose.yml up -d
