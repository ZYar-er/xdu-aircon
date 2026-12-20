# xdu-aircon

专为**西安电子科技大学（XDU）宿舍空调**打造的轻量级**定时调度与守护服务**，面向 **OpenWrt 路由器**与通用 **Linux** 设备设计。

> 初衷：冬季早晨宿舍 06:30 来电前气温极低，起床非常难受。相比手机端手动遥控工具，本项目专注于常驻路由器/Linux 的**可靠定时开机**——能在宿舍夜间断电（如周日–周四 23:30 断电、次日 06:30 复电）、路由器冷启动与 NTP 校时跳变后自动补跑重试，确保空调真正开机预热。

## 界面预览

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/schedules.jpg" alt="定时首页" width="180" /><br />
      <sub><b>定时首页</b> · 倒计时与快捷关机</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/schedule-modal.jpg" alt="新建定时任务" width="180" /><br />
      <sub><b>新建定时</b> · 预设与星期规则</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/remote.jpg" alt="轻量遥控" width="180" /><br />
      <sub><b>轻量遥控</b> · 室温与模式应急控制</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/settings.jpg" alt="系统设置" width="180" /><br />
      <sub><b>系统设置</b> · IMEI 绑定与断电容错</sub>
    </td>
  </tr>
</table>

## 核心特性

- **零依赖单静态二进制**：纯 Go 标准库实现（`CGO_ENABLED=0`），不引入 SQLite 或外部运行时，内置嵌入式原生 Web 面板，同时兼容 OpenWrt（musl）与各发行版 Linux（glibc）。
- **以「定时」为核心的交互设计**：
  - **定时（主页面）**：下一次定时倒计时与一键「跳过本次」、一键「放假暂停全部定时」、快捷定时关机（1h/2h/3h/自定义）、每日/按星期/单次规则、完整制热/电辅热/风速/扫风动作配置，以及每条任务的实时重试/上次执行状态。
  - **遥控（轻量辅助）**：简洁的开关、防抖调温、模式/风速切换与辅助功能，应急使用。
  - **设置**：支持直接粘贴 15 位 IMEI 或微信扫码链接自动提取；默认集成 `Asia/Shanghai (UTC+8)` 固定时区回退，不依赖 OpenWrt 缺失的 `zoneinfo` 时区数据库。
- **断电与重启容错**：
  - 每 10 秒基于单调时钟唤醒并缓存时区解析，平时零磁盘读、零网络请求；开机默认提供 20 秒 NTP 校时宽限期（检测到校时跳变即刻解除），避免 OpenWrt 冷启动或 `sysfixtime` 导致误判，仍在重试窗口（默认 10 分钟、每 30 秒重试）内时自动补跑并按上游协议顺序下发 + 回读确认。
  - 仅在配置修改或任务结束时原子写入单个 `config.json`，最大限度减少对 OpenWrt Flash 的擦写损耗。
- **两个构建版本**：
  - **OpenWrt 精简版（`lite`，`-tags lite,nethttpomithttp2,embedgzip`）**：遵循 OpenWrt 打包规范默认不使用 UPX（避免破坏 SquashFS/UBIFS 压缩并增加常驻 RAM），而是通过裁剪图像解码库、HTTP/2 协议栈、合并并预 gzip 内嵌前端以及在 `procd` 中默认配置 `GOGC=20`、`GOMEMLIMIT=16MiB` 来同时压低闪存与内存占用；支持直接填写 IMEI、粘贴扫码链接以及浏览器原生 `BarcodeDetector`。
  - **通用 Linux 完整版（`full`，`-tags embedgzip`）**：额外内置基于 `traintime_pda` PR #209 移植的纯 Go **模板二维码识别器**，可在网页端直接拍照或上传模糊/带 Logo 的机身二维码贴纸进行识别。
- **访问控制**：默认局域网免密直连；在设置中配置管理密码后自动启用 `HttpOnly + SameSite=Strict` 签名 Cookie、CSRF 校验与登录防爆破限流。

---

## 快速安装

### 1. OpenWrt / ImmortalWrt 路由器（支持 `.apk` 与 `.ipk`）

先确认路由器使用的包管理器与精确包架构（均可在路由器 SSH 执行）：

- **OpenWrt 25.12+ / 新版 ImmortalWrt（`apk` 软件包，v3 格式）**：

  ```sh
  apk --print-arch   # 或 cat /etc/apk/arch
  apk update
  apk add --allow-untrusted ./xdu-aircon_<version>_<arch>.apk
  # 若某些快照版提示本地包不在软件源中，可追加 --force-non-repository
  ```

- **OpenWrt 24.10 及更早版本 / 旧版 ImmortalWrt（`opkg` `.ipk` 软件包）**：

  ```sh
  opkg print-architecture
  opkg update
  opkg install ./xdu-aircon_<version>_<arch>.ipk
  ```

**常见路由器架构对照**（**注意不要混用 `aarch64_generic` 与 `aarch64_cortex-a53`**）：

| 包架构 | 常见平台 / 典型设备 |
| --- | --- |
| `aarch64_cortex-a53` | MT7981 / MT7986 / IPQ60xx（小米 AX3000T、红米 AX6000、GL.iNet MT6000 等） |
| `aarch64_cortex-a72` | BCM2711（树莓派 4 等） |
| `aarch64_generic` | Rockchip RK3328 / RK3399（NanoPi R2S / R4S 等通用 ARM64） |
| `x86_64` | x86 软路由 / 虚拟机 |
| `mipsel_24kc` | MediaTek MT7621（红米 AC2100、新路由 3 等） |
| `mips_24kc` | Qualcomm Atheros ATH79 |
| `arm_cortex-a7_neon-vfpv4` | 32 位 ARMv7 路由器 |

也可使用一键安装脚本（直接安装二进制 + `procd` 自启脚本，无需区分 `.apk` / `.ipk`）：

```sh
sh deploy/install.sh
# 若已有本地编译产物：
sh deploy/install.sh --binary ./dist/xdu-aircon-lite-linux-arm64
```

安装后默认监听 `:8080`，配置文件与持久化数据位于 `/etc/xdu-aircon/env` 与 `/etc/xdu-aircon/config.json`。浏览器打开 `http://<路由器IP>:8080` 即可完成 IMEI 绑定和定时设置。

> **忘记 Web 管理密码？** SSH 登录路由器执行：
> ```sh
> /etc/init.d/xdu-aircon stop
> /usr/bin/xdu-aircon -data /etc/xdu-aircon -reset-password
> /etc/init.d/xdu-aircon start
> ```

### 2. 通用 Linux（systemd）

```bash
sudo install -m 0755 dist/xdu-aircon-linux-amd64 /usr/local/bin/xdu-aircon
sudo install -m 0644 deploy/systemd/xdu-aircon.service /etc/systemd/system/xdu-aircon.service
sudo systemctl daemon-reload
sudo systemctl enable --now xdu-aircon
```

### 3. Docker Compose

```bash
docker compose up -d --build
```

访问 `http://<宿主机IP>:8080`，配置数据持久化在 `xdu-aircon-data` 卷中。

---

## 绑定空调 IMEI

1. 查看空调机身右侧二维码贴纸，或用微信扫描二维码获取形如 `https://gxkt.juhaolian.cn?imei=86xxxxxxxxxxxxx` 的链接。
2. 在面板「设置」页面直接粘贴完整链接（自动提取 15 位数字）或输入 15 位 IMEI；若使用完整版（`full`），也可直接拍照或上传贴纸照片自动解析。
3. 点击「测试连通」验证上游能正常返回室温与空调状态，然后保存即可。

---

## 本地编译与打包

需要 **Go 1.24+**（零第三方 Go 模块依赖）；若要在本地生成 OpenWrt 25.12+ `.apk`，还需 `apk-tools >= 3.0`（可通过 `bash deploy/openwrt/install-apk-tools.sh` 编译安装）：

```bash
# 运行全部单元测试（含 full 与 -tags lite 双模式 + race 检测）
make test

# 编译本机完整版与 OpenWrt 精简版
make build
make build-lite

# 交叉编译全架构产物到 dist/（默认遵循 OpenWrt 规范不用 UPX；极端小闪存可手动传 UPX=1）
make build-all

# 生成 OpenWrt .ipk 与 .apk 安装包到 dist/
make ipk
make apk
make packages   # 同时生成全部 .ipk 与 .apk
```

### 命令行参数与环境变量

| 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `-listen` | `AIRCON_LISTEN` | `:8080` | HTTP 监听地址 |
| `-data` | `AIRCON_DATA_DIR` | `./data` | `config.json` 存储目录 |
| `-tz` | `AIRCON_TZ` | `Asia/Shanghai` | 初始化时区 |
| `-startup-grace` | `AIRCON_STARTUP_GRACE_SEC` | `20` | 启动后等待 NTP 校时稳定的宽限秒数（`<=0` 关闭） |
| `-reset-password` | — | `false` | 清除已保存的密码后退出 |
| `-version` | — | `false` | 打印版本与构建类型后退出 |
| — | `GOGC` / `GOMEMLIMIT` | OpenWrt 默认 `20` / `16MiB` | 控制路由器下 Go 运行时 GC 频率与内存软上限，可在 `/etc/xdu-aircon/env` 调整或置空恢复默认 |

### 外部调用提示

在未启用密码保护时，可通过 `POST /api/control`、`POST /api/pause` 等接口配合 iOS 快捷指令或脚本触发；所有写接口需携带请求头 `X-Requested-With: 1`。

---

## 项目结构

```text
cmd/xdu-aircon/         程序入口与 CLI 参数处理
internal/aircon/        聚好联上游协议适配、串行控制与回读确认
internal/config/        原子 JSON 持久化、OpenWrt 时区回退、PBKDF2 密码校验
internal/qr/            IMEI 提取与 PR #209 模板二维码识别器（lite 构建下自动裁剪）
internal/scheduler/     断电/重启/NTP 跳变容错调度器
internal/web/           HTTP API、会话鉴权及内嵌静态前端（internal/web/static/）
deploy/                 OpenWrt procd 脚本、IPK 打包脚本、systemd 与安装脚本
```

## 致谢与协议

- 空调控制协议接口分析及设计思路参考自：
  - [BenderBlog/traintime_pda](https://github.com/BenderBlog/traintime_pda)（含 [PR #209](https://github.com/BenderBlog/traintime_pda/pull/209) 模糊带 Logo 空调贴纸二维码模板识别算法）
  - [zjc1772665101-source/xdyou-ac-server](https://github.com/zjc1772665101-source/xdyou-ac-server)
- 协议适配模块（`internal/aircon/protocol.go`）与二维码模板识别模块（`internal/qr/template_reader.go`）沿用上游对应的 **MPL-2.0** 许可证（见 [LICENSE-MPL-2.0](LICENSE-MPL-2.0)），项目其余原创代码采用 **MIT** 许可证（见 [LICENSE](LICENSE)）。
