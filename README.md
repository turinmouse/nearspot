# NearSpot

NearSpot 在已 root 的 arm64 Android 上运行。手机断开 Wi-Fi 且热点关闭时，守护进程间歇扫描 Apple BLE 广播。它用配置的 IRK 解析私有地址，或匹配控制器已解析的配对身份地址。同一扫描窗口内达到信号阈值的帧数满足要求后，通过系统网络共享服务开启 Wi-Fi 热点，由 Android 提供 DHCP 和 NAT。

## 安装与配对

在 KernelSU 管理器中安装构建产物 `dist/nearspot-v0.1.0.zip` 并重启。先让 Android 与自己的手机完成蓝牙配对。

安装完成后可在 KernelSU 管理器中打开 NearSpot 的模块 WebUI，从包含可用 IRK 的已配对蓝牙设备中选择目标设备，并切换两项自动化策略：

- 近距自动启用热点（`auto_hotspot`）
- 接入 Wi-Fi 自动关闭热点（`stop_hotspot_on_wifi`）

WebUI 通过 `nearspotd ui-state` 和 `nearspotd ui-apply` 读写配置并向守护进程发送 `SIGUSR1` 重载，仅展示已解析 IRK 的已配对设备且不向页面暴露明文 IRK。如需查看全部蓝牙记录（包括加密或无 IRK 条目）或在 root shell 中手动配置，可执行以下命令。

```sh
su
bin=/data/adb/modules/nearspot/bin/arm64/nearspotd
"$bin" discover-irk
vi /data/adb/nearspot/config.conf
```

按设备名称和地址确认 iPhone，将输出的 IRK 填入 `irks=`。部分 ROM 加密或不提供 LE_KEY_PID。工具会标出可识别的加密条目。若控制器能将广播地址解析为配对身份地址，可填写 `identity_macs=`。IRK 属于配对密钥，请妥善保管命令输出。

在 KernelSU 中执行模块操作以重载配置。也可在 root shell 中检查状态，或手动验证广播和共享功能。

```sh
"$bin" status -json
"$bin" scan-once -duration 4s
"$bin" check-rpa -irk ec0234a357c8ad05341010a60a397d9b -mac 70:81:94:0D:FB:AA
"$bin" tether-start
"$bin" tether-stop
```

上述 IRK 和地址是规范测试向量。首次安装时目标为空，状态为 `paused_no_target`。配置文件在模块升级时保留，卸载时删除。

## 配置

每行一个键值对。支持成对引号，空行及以 # 或分号起始的注释行。列表用逗号分隔。

| 键 | 默认值 | 含义 |
| --- | --- | --- |
| irks | 空 | 16 字节大端十六进制，或带 le:、base64: 前缀 |
| identity_macs | 空 | 配对身份 MAC 列表 |
| auto_hotspot | true | 断开 Wi-Fi 时扫描目标 BLE 广播并自动开启热点 |
| stop_hotspot_on_wifi | false | 检测到连入 Wi-Fi 后立即关闭当前热点 |
| continuity_types | 空 | 允许的 TLV 类型，例如 0x10,0x0f。空值接受任意非空 Apple 载荷 |
| rssi_threshold | -65 | 信号阈值，-100 至 -10 dBm |
| confirm_hits | 2 | 单个窗口所需帧数，1 至 20 |
| scan_duration_seconds | 4 | 窗口秒数，1 至 30 |
| backoff_seconds | 5,5,10,15,30,60,120,300 | 扫描间隔，每项 1 至 3600 秒，非递减 |
| wifi_disconnect_grace_seconds | 0 | 断开 Wi-Fi 后等待 0 至 60 秒 |
| trigger_cooldown_seconds | 60 | 开启成功后等待 5 至 3600 秒 |
| hotspot_off_cooldown_seconds | 120 | 热点关闭后等待 0 至 3600 秒 |
| idle_poll_seconds | 300 | 空闲环境检查间隔，5 至 600 秒 |
| scanner_uid | auto | auto 依次尝试 1000、2000、0，也可指定一个 |
| hotspot_command | 空 | 可选的 root shell 热点启动命令 |
| data_dir | /data/adb/nearspot | 状态、锁及日志目录，变更后需重启进程 |
| bridge_path | /data/adb/modules/nearspot/bridge.jar | Android 桥接程序 |
| max_log_bytes | 524288 | 单个日志文件上限，4096 至 10485760 字节 |
| debug | false | 记录扫描统计 |

## 扫描调度

暂停优先级依次为自动热点关闭、目标为空、热点已开启、Wi-Fi 已连接、蓝牙已关闭。开启 `stop_hotspot_on_wifi` 后，只要同时检测到 Wi-Fi 已连接且热点已开启，守护进程就会立即调用共享服务关闭热点，并在异步关闭期间按退避表限制重试频率。即使关闭 `auto_hotspot` 或尚未选择手机，该开关仍独立生效。网络事件唤醒检查，检测到条件变化时取消进行中的扫描。扫描窗口使用低延迟模式并在达到所需帧数后立即停止。恢复蓝牙后立即扫描。Wi-Fi 断开后从第一档重新计时。窗口未命中或发生错误时，按退避表逐档延长等待，达到末档后维持该间隔。开启热点前再次检查环境。启动失败按当前档位冷却，成功后进入触发冷却，观察到热点关闭后进入关闭冷却。

SIGHUP 重读配置。SIGUSR1 另会重置退避并唤醒检查。每轮还会检查配置文件修改时间。解析错误保留上一份有效配置，错误写入 runtime.json。

## 构建与验证

使用 mise.toml 指定的 Go、Java 和 shellcheck。Go 代码仅使用标准库。桥接构建需要 Android Build Tools 的 d8，或首次下载固定版本 R8。

```sh
mise run test
mise run lint
mise run build:daemon
mise exec -- ./scripts/build-bridge.sh --fetch-r8
mise run package
```

当前未进行 Android 真机验证。扫描权限、后台广播频率、系统服务输出及热点授权可能随 ROM 和版本变化。在目标设备上用 scan-once、status 和 tether-start 验证扫描、共享地址分配及客户端联网。
