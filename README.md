# NearSpot

NearSpot 是一个运行在已 root 的 `arm64` Android 设备上的 KernelSU 模块。当本机断开 Wi-Fi 且热点关闭时，守护进程会间歇扫描目标 iPhone / Apple 设备的 BLE 广播，使用蓝牙 IRK 解析随机私有地址（RPA）或匹配控制器已解析的配对身份地址；在单个扫描窗口内达到信号阈值与命中帧数后，自动调用系统网络共享服务开启 Wi-Fi 热点（由 Android 原生提供 DHCP 与 NAT）。同时支持在重新连入 Wi-Fi 后自动关闭热点。

## 特性

- **BLE 近距自动启用热点**：断开 Wi-Fi 时自动扫描 Apple BLE 广播，按 IRK 或配对身份地址识别目标设备，信号强度与命中帧数达标后自动开启系统热点。
- **接入 Wi-Fi 自动关闭热点**：独立策略开关，检测到本机连入 Wi-Fi 后立即停用当前热点。
- **KernelSU WebUI 管理**：在管理器内直接查看运行状态、选择已配对的目标设备并切换自动化策略，修改后自动热重载，且不向页面暴露明文 IRK。
- **事件唤醒与退避调度**：通过 netlink 监听网络变更快速响应 Wi-Fi 断开与重连；扫描窗口命中即停，未命中时按退避表逐步拉长间隔以降低功耗。
- **轻量实现**：守护进程 `nearspotd` 仅依赖 Go 标准库，搭配 Android `app_process` 桥接程序 `bridge.jar` 调用系统蓝牙与网络共享能力。

## 环境要求

- 已 root 的 `arm64` Android 设备
- KernelSU、APatch 或兼容的模块管理器
- 目标 iPhone / Apple 设备已与该 Android 设备完成系统蓝牙配对

## 安装与使用

### 1. 安装模块并配对蓝牙

1. 从构建产物或 Release 获取模块包 `nearspot-v0.1.0.zip`（本地构建后位于 `dist/nearspot-v0.1.0.zip`）。
2. 在 KernelSU / APatch 管理器中刷入模块并重启设备。
3. 在 Android 系统蓝牙设置中，先与自己的 iPhone 完成蓝牙配对。

### 2. 通过 WebUI 配置（推荐）

在 KernelSU / APatch 管理器中打开 NearSpot 的模块 WebUI：

- 从包含可用 IRK 的已配对蓝牙设备中选择目标设备；
- 按需切换两项自动化策略：
  - **近距自动启用热点**（`auto_hotspot`）
  - **接入 Wi-Fi 自动关闭热点**（`stop_hotspot_on_wifi`）

WebUI 通过 `nearspotd ui-state` 和 `nearspotd ui-apply` 读写配置并向守护进程发送 `SIGUSR1` 重载，仅展示已解析 IRK 的已配对设备，不向页面暴露明文 IRK。

### 3. 命令行手动配置与验证

如需查看全部蓝牙记录（包括加密或无 IRK 条目），或在 root shell 中手动配置与调试，可执行：

```sh
su
bin=/data/adb/modules/nearspot/bin/arm64/nearspotd
"$bin" discover-irk
vi /data/adb/nearspot/config.conf
```

根据设备名称和地址确认目标设备，将输出的 IRK 填入 `irks=`。部分 ROM 会加密或不提供 `LE_KEY_PID`，工具会标出可识别的加密条目；若蓝牙控制器能够将广播地址解析为配对身份地址，可填写 `identity_macs=`。

> **注意**：IRK 属于蓝牙配对密钥，请妥善保管 `discover-irk` 输出和配置文件，切勿公开分享。

配置完成后，可在管理器中执行模块操作（Action）以重载配置，或在 root shell 中检查状态、验证广播匹配和热点启停：

```sh
"$bin" status -json
"$bin" scan-once -duration 4s
"$bin" check-rpa -irk ec0234a357c8ad05341010a60a397d9b -mac 70:81:94:0D:FB:AA
"$bin" tether-start
"$bin" tether-stop
```

上述 `check-rpa` 中的 IRK 和地址为蓝牙规范测试向量。首次安装时目标为空，守护进程状态为 `paused_no_target`。配置文件位于 `/data/adb/nearspot/config.conf`，在模块升级时保留，卸载模块时连同数据目录一并清理。

## 配置说明

配置文件位于 `/data/adb/nearspot/config.conf`，每行一个键值对，支持成对引号、空行及以 `#` 或 `;` 开头的注释行，列表项使用逗号分隔。

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| `irks` | 空 | 16 字节大端十六进制 IRK 列表，支持 `le:`、`base64:` 前缀 |
| `identity_macs` | 空 | 配对身份 MAC 地址列表 |
| `auto_hotspot` | `true` | 断开 Wi-Fi 时扫描目标 BLE 广播并自动开启热点 |
| `stop_hotspot_on_wifi` | `false` | 检测到连入 Wi-Fi 后立即关闭当前热点 |
| `continuity_types` | 空 | 允许的 Apple Continuity TLV 类型（如 `0x10,0x0f`）；留空接受任意非空 Apple 载荷 |
| `rssi_threshold` | `-65` | 信号强度阈值，范围 `-100` 至 `-10` dBm |
| `confirm_hits` | `2` | 单个扫描窗口所需命中帧数，范围 `1` 至 `20` |
| `scan_duration_seconds` | `4` | 单次扫描窗口时长，范围 `1` 至 `30` 秒 |
| `backoff_seconds` | `5,5,10,15,30,60,120,300` | 未命中/异常时的退避扫描间隔，每项 `1` 至 `3600` 秒且非递减 |
| `wifi_disconnect_grace_seconds` | `0` | 断开 Wi-Fi 后的延迟等待时长，范围 `0` 至 `60` 秒 |
| `trigger_cooldown_seconds` | `60` | 自动开启热点成功后的冷却时长，范围 `5` 至 `3600` 秒 |
| `hotspot_off_cooldown_seconds` | `120` | 检测到热点关闭后的冷却时长，范围 `0` 至 `3600` 秒 |
| `idle_poll_seconds` | `300` | 空闲状态环境轮询间隔，范围 `5` 至 `600` 秒 |
| `scanner_uid` | `auto` | BLE 扫描使用的 UID：`auto` 依次尝试 `1000`、`2000`、`0`，也可指定单个 UID |
| `hotspot_command` | 空 | 可选的自定义 root shell 热点启动命令 |
| `data_dir` | `/data/adb/nearspot` | 状态、锁文件与日志目录，修改后需重启守护进程 |
| `bridge_path` | `/data/adb/modules/nearspot/bridge.jar` | Android Java 桥接程序路径 |
| `max_log_bytes` | `524288` | 单个日志文件大小上限，范围 `4096` 至 `10485760` 字节 |
| `debug` | `false` | 是否记录详细扫描统计信息 |

## 调度与运行机制

- **暂停优先级**：`auto_hotspot` 关闭 > 目标为空 > 热点已开启 > Wi-Fi 已连接 > 蓝牙已关闭。
- **Wi-Fi 自动关热点**：开启 `stop_hotspot_on_wifi` 后，只要同时检测到 Wi-Fi 已连接且热点已开启，守护进程就会立即调用共享服务关闭热点，并在异步关闭期间按退避表限制重试频率；即使关闭 `auto_hotspot` 或未选择目标设备，该策略仍独立生效。
- **快速唤醒与退避**：网络状态变化（netlink 事件）会唤醒环境检查并取消进行中的无效扫描。扫描窗口使用低延迟模式并在达到 `confirm_hits` 后立即停止；恢复蓝牙后立即扫描，Wi-Fi 断开后从退避表第一档重新计时；窗口未命中或出错时按退避表逐档延长等待，到达末档后保持该间隔。
- **冷却保护**：开启热点前会再次复检环境状态；启动失败按当前档位冷却，启动成功后进入触发冷却，观察到热点关闭后进入关闭冷却。
- **热重载**：`SIGHUP` 重新读取配置；`SIGUSR1` 还会重置退避档位并立即唤醒检查；守护进程每轮也会检查配置文件修改时间。配置解析失败时保留上一份有效配置，并将错误信息写入 `runtime.json`。

## 本地构建与验证

项目使用 `mise.toml` 管理 Go、Java 17 和 `shellcheck` 工具链。Go 代码仅依赖标准库；构建 `bridge.jar` 需要 Android Build Tools 的 `d8`，或在首次构建时通过 `--fetch-r8` 下载固定版本的 R8。

```sh
mise run test
mise run lint
mise run build:daemon
mise exec -- ./scripts/build-bridge.sh --fetch-r8
mise run package
```

打包完成后会生成 `dist/nearspot-v0.1.0.zip`（版本由 `module/module.prop` 决定）。

## 兼容性与排查

BLE 扫描权限、后台广播频率、系统服务输出格式（如 `dumpsys tethering`）及热点授权策略可能因 Android 版本和 ROM 定制而有所不同。若在新设备或新 ROM 上遇到异常，可在 root shell 中通过以下方式排查：

- 使用 `nearspotd status -json` 查看当前阶段与最近错误；
- 使用 `nearspotd scan-once -duration 4s` 检查是否能捕获并匹配目标广播；
- 使用 `nearspotd tether-start` / `nearspotd tether-stop` 验证系统热点启停、地址分配与客户端联网；
- 查看 `/data/adb/nearspot/nearspot.log` 与 `/data/adb/nearspot/runtime.json` 获取运行日志与状态快照。

## 许可证

本项目采用 [MIT License](LICENSE) 开源。
