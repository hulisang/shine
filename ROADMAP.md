# Shine 项目计划表（Roadmap & Status）

> **定位**：基于 [Viva](https://github.com/vivaui/viva)（纯 Go + 原生 GPU 渲染，无 WebView）构建的 [Mihomo](https://github.com/metacubex/mihomo) 桌面客户端，参考 [Sparkle](https://github.com/xishang0128/sparkle) 的视觉与功能体系。
>
> **架构基线**：Windows 优先。托管模式由 Shine 管理独立 sidecar，控制器支持 Windows Named Pipe 和 TCP HTTP/WS；外部模式通过 HTTP/WS 连接已有控制器，不负责其进程生命周期。为 macOS/Linux 保留 `internal/sys` 接口和 Unix Socket 客户端支持。
>
> **最后更新**：2026-12-05

## 里程碑与依赖

| 阶段 | 交付目标 | 状态 / 完成条件 |
| :--- | :--- | :--- |
| **Phase 1** | Windows MVP：导入订阅、启动内核、切换节点、接管并恢复系统代理 | **已完成（2026-11-26）**。1.2–1.4 自动化回归、Windows 原生实机验收及便携测试包闭环均已通过。 |
| **Phase 2** | 配置合并规则、侧边栏/代理/订阅体验、DNS、Sniffer、Windows TUN | **已完成（2026-11-30）**。2.1–2.3 已通过，2.4 按 Windows 宿主机隔离实测与 Windows Sandbox 原生补验的分轮证据通过，含三个 TUN 栈、侧边栏开关、系统 DNS、UAC 和故障恢复。 |
| **Phase 3** | Override、资源管理、内核版本切换、连接排序、PAC | **进行中（2026-12-05）**。Viva 已升至 `v0.6.12`（`026eea6`）；Override 管理与生效配置对比已完成实现与自动化/无头回归（`80a085d`），待实机与真实内核补验。 |
| **Phase 4** | Windows 桌面打磨、正式分发与更新、macOS/Linux、WebDAV | **待开始**。按平台分别验收，不阻塞 Windows 测试包。 |

**当前优先级**：完成 Override 的真实内核与 Windows 原生窗口补验，随后推进 Phase 3 的 Resources 管理。

## Phase 1：Windows MVP 与实机验收

### 1.1 基础功能范围（不代表已验收）

本节只记录已有实现；勾选只用于下方已实际通过的验证项，不把源码存在、模拟测试通过或功能部分通过记作整项完成。

- 工程与配置：Viva `v0.6.8`，`config.json` 原子写盘，`profiles/`、`work/`、`cores/` 目录管理；订阅下载、流量/到期及文件名解析、YAML 解析与运行时配置生成。
- 内核与通信：Mihomo REST/WS 客户端、Windows Named Pipe/Unix Socket 传输、Sidecar 二进制检测、Windows 隐藏控制台、控制器就绪探测、外部 HTTP/WS 控制器直连。
- Windows 集成：WinINet 系统代理读写与刷新、开机自启、打开目录、窗口与托盘图标；非 Windows 的系统集成仍为占位。
- 主框架：双栏布局、深浅色和 5 套强调色、出站模式切换、系统代理快捷开关、实时流量、Toast、托盘菜单与关闭到托盘；WS 状态经 `OnWake` 更新 UI。
- 8 个页面：
  - **代理**：搜索、排序、分组折叠、多列节点卡片、延迟着色、整组/单节点测速。
  - **订阅**：URL 导入、空白订阅、流量进度、切换/更新/删除、YAML 弹窗编辑。
  - **连接**：Active/Closed 切换、搜索、虚拟表格、详情、关闭单个/全部连接。
  - **规则**：搜索与虚拟表格。
  - **日志**：级别筛选、搜索、暂停/继续、清空、虚拟列表。
  - **系统代理**：开关、主机、Bypass 编辑与重置。
  - **Mihomo 内核**：状态/PID/内存、托管/外部模式、IPC、二进制检测、端口、日志级别、Allow LAN、IPv6、测速 URL。
  - **设置**：主题、强调色、关闭到托盘、开机自启、数据目录。

### 1.2 本轮自动化验证（2026-11-26）

环境：Windows amd64（Build 28000）、Go `1.27.0`、Viva `v0.6.8`、Shine `41f45cf`。使用隔离 `APPDATA`/`HOME`/`SHINE_DATA_DIR` 与临时构建产物，未启动真实内核或改动真实 WinINet、自启动、浏览器、Sparkle；验证后已清理临时二进制、截图与构建产物。

- [x] `go vet ./...`、`go vet -tags vivadev ./...`、`viva vet` 均以 0 退出，无告警。
- [x] `go test -v -count=1 ./...`（69 个顶层测试、48 个子测试：`shine` 6、`config` 6、`mihomo` 15、`state` 28、`sys` 14，含[无头 UI 回归](main_test.go)覆盖默认 1080 × 700 和最小 860 × 560 尺寸）及全量 `go test -race -count=1 ./...` 均通过。
- [x] `viva build`：重新生成 Windows amd64 Release 可执行文件，11.52 MiB（12,081,152 B，stripped）。
- [x] `-tags vivahead`：深浅色下均导航过 8 页，16 次 `expect named` 通过；确认 5 个强调色控件（`Sky`、`Indigo`、`Emerald`、`Amber`、`Rose`）存在，切换后 `Emerald`（`0x10b981`）与 `Light` 写入隔离 `config.json`。
- [x] `-tags vivahead` 全页布局：使用长数据目录，在 1080 × 700 逻辑像素下复跑，深浅色各 **8/8 页**通过 `expect layout clean`。核对订阅页深浅色两套截图：`Work dir` 末尾显示省略号，未挤压侧边栏或 `+ New Blank`、`Reload Core` 操作按钮。

### 1.3 发布前阻断项

- [x] **P0 · [系统代理恢复](internal/sys/proxy_controller.go)**：真实 WinINet/浏览器实机验收已通过。接管前持久化原始代理值并校验托管内核的本机监听；关闭代理、停核、正常退出或内核意外退出时恢复，Shine 被强制结束后在下次启动恢复。按 Sparkle 保留开启偏好，但只有验证新内核后才自动接管；发现外部改动则保留改动并撤销自动接管。关闭到托盘不释放。
  - [x] **隔离回归**：假注册表、临时 Windows 测试键和回环监听验证快照、恢复、竞争和监听归属；子进程与应用状态测试覆盖退出、停核和恢复失败。Windows Release 构建、`go vet`、`viva vet` 和 Go 测试通过。隔离无头应用验证待接管的偏好跨重启保留、可取消，关闭到托盘不退出；深浅色各 8 页布局与控件命名通过。该轮隔离回归未写入真实 Windows 系统代理设置。
  - [x] **实机验收（2026-11-25）**：Windows amd64（Build 28000），Shine `0.1.0` 原生 Release，官方 Mihomo `v1.19.34`（托管 TCP 控制器），Edge `158.0.4370.33` 临时配置、禁用扩展。用隔离的 Shine 数据目录和恢复日志目录，临时修改当前账号的真实 WinINet 代理。开启时同一个 Edge 会话与 WinINet `PRECONFIG` 客户端均经 Mihomo 到达本地 HTTP 测试页，关闭后均无法再到达。手动关闭、停核、正常退出、内核崩溃及强制结束 Shine 后重开均恢复原值；关闭到托盘保持接管，停核保留偏好且重启内核后重新接管。外部修改绕过列表后，Shine 保留改动、恢复其余值并关闭自动接管。撤销测试改动后独立核对代理注册表值与验收前逐字节一致；已核对截图并清理测试进程和临时文件，未操作 Sparkle 或 ZeroOmega。
- [x] **P1 · [Sidecar 生命周期](internal/mihomo/manager.go)**：托管 HTTP/WS 与 Named Pipe 连接在发送请求前校验服务端 PID；外部控制器保持原有直连行为。进程退出会取消 client、关闭 WS 并清理旧快照；未确认退出时禁止重启。Unix 先发 `SIGTERM`、超时再强制终止；Windows 隐藏控制台的 Mihomo 明确显示 `Forced`，不伪称优雅停止。验证：Windows 真实 Mihomo `v1.19.34` 经 Named Pipe/TCP 启停、崩溃、立即重启和退出；同端口其他 Mihomo 未被接管或终止；WSL/Linux 生命周期 race 测试通过。验证期间 WinINet 代理值未改变。
- [x] **P1 · [订阅配置应用](internal/config/profile.go)**：活动订阅文件无法读取或解析失败时明确报错，不拿空配置替代。串行执行配置生成与重载；最后一次切换成功后，较早的请求不能覆盖它。配置被拒绝时保留上一份已确认生效的配置，UI 区分已选择和已生效。Phase 2 的订阅自动更新复用同一个应用入口。
  - [x] **真实内核联调（2026-11-25）**：Windows amd64（Build 28000），Shine `0.1.0` 原生 `-tags vivahead` 构建，官方 Mihomo `v1.19.34` Windows amd64（已校验 SHA-256），托管 TCP 控制器。切换 Alpha → Beta 后，通过 `/rules` 确认 Beta 已生效。随后切到含非法规则类型的配置，内核返回 HTTP 400；界面显示 `Invalid` 已选中、`Applied: Beta · Apply failed`，内核规则仍为 Beta，`work/config.yaml` 字节不变。
  - [x] **自动化回归**：覆盖坏 YAML、快速切换、启动时切换、内核拒绝后保留上一份，以及结果不明确时阻止继续重载、待重启确认。Windows 全量和 WSL/Linux 的 `config`、`mihomo`、`state` 竞态测试通过。
- [x] **P1 · [外部控制器边界](internal/state/profile_apply.go)**：MVP 支持连接、查看状态及运行时操作（如切换出站模式）；停止和退出只断开，不终止外部进程。外部模式不下发 Shine 的订阅配置或本机配置路径，不生成托管运行配置，也不接管 Windows 系统代理。
  - [x] **真实内核联调（2026-11-25，同上环境）**：独立外部 TCP Mihomo 经 UI 从 Rule 切到 Global，控制器确认已生效。切换本地订阅并点击 `Reload Core` 后，外部规则和配置文件字节不变；执行 Stop 再退出 Shine 后，外部进程仍响应 `/version`。
  - [x] **自动化回归**：覆盖外部会话不下发订阅、不生成或改写运行配置，并保留运行时模式切换能力。两项 P1 联调均使用隔离数据目录，禁用系统代理，未操作真实 WinINet、浏览器或 Sparkle；已核对截图并清理测试产物。这是无头界面与真实内核联调，不是原生桌面或 GPU 验收。

### 1.4 Windows 实机验收与测试包

- [x] **Windows 原生桌面基础检查**：启动 Release 构建，D3D11 模块已加载，150% 缩放下实际窗口渲染正常；设置页切换浅色并写入配置，窗口客户区从 1620 × 1050 缩到 1470 × 945；禁用「关闭到托盘」时正常退出。已核对原生截图。
- [x] **真实 Mihomo 通信**：Windows 上用无头界面驱动 Mihomo `v1.19.34`（官方 Windows amd64 产物，已校验 SHA-256）。托管 Named Pipe（确认界面显示 IPC，而非 TCP 回退）、托管 HTTP/WS 和外部 HTTP/WS 均显示版本与 WS 内存数据，Rule/Global 切换由控制器状态确认。托管停止后端口关闭；断开外部模式后，外部进程继续响应 API。
- [x] **本地订阅与代理链路**：在上述 Named Pipe 联调中，从回环 HTTP 服务导入订阅，核对元数据、YAML 落盘和内核重载；界面切换节点后核对控制器返回值；通过本机代理端口发请求并在连接页、日志页看到对应数据。此项未改 Windows 系统代理，也未使用外部订阅或浏览器。
- [x] **订阅页长路径复测**：用隔离长路径目录启动 Windows Release，在 150% 缩放下确认路径以省略号结尾、侧边栏未被挤压，`New Blank` 和 `Reload Core` 完整可见。已核对原生截图。
- [x] **Profiles 卡片操作行与长名称（2026-11-26）**：Windows amd64（Build 28000，150% 缩放），当前 Shine 原生 Release 配合完全本地的虚构本地档案和未激活订阅。WGC 截图确认超长档案名省略显示，`remote` 徽标及 Activate、Update、Edit、Delete 均完整可见；点击 Edit 后，弹窗固定标题与关闭按钮不重叠，档案名在正文中省略显示，点击关闭正常返回。核心保持 Stopped，系统代理显示 Off；未请求订阅、启动内核或操作系统代理、自启、浏览器、Sparkle。测试进程正常退出，截图与隔离产物已清理。长名称布局和弹窗回归覆盖默认及最小逻辑窗口尺寸，全量 Go race 测试通过。
- [x] **自动化回归补齐**：1.3 与 1.4 故障路径回归已补齐并提交（见下方「故障与恢复」），1.2 构建与 `-tags vivahead` 基线已于 2026-11-26 在 `41f45cf` 复跑通过；继续用 [无头 UI 测试](main_test.go) 验证交互，不代替实机项。
- [x] **中文 IME（代理页搜索框）**：Windows Release、150% 缩放下实际输入 `zhongwen`，搜索框显示拼音组字，系统候选窗显示「中文」；按空格后候选窗关闭，搜索框显示已提交的「中文」。已核对原生截图，未用粘贴代替输入法。
- [x] **Windows 托盘**：在 Explorer 通知区域看到 Shine 图标；启用「关闭到托盘」后发送原生窗口关闭请求，确认窗口隐藏、进程仍在。通过 Explorer 图标的 UI Automation 激活恢复同一窗口；再关闭后右键图标，选择原生菜单 `Quit Shine`，确认进程以 0 退出且图标消失。
- [x] **Windows 100% 缩放**：在系统显示设置临时切到 100%，确认 Release 窗口为 Per-Monitor V2 且 `GetDpiForWindow=96`。核对 1080 × 700 客户区下代理页和设置页的原生截图及设置页交互；测试后确认恢复原来的 150%（144 DPI）。
- [x] **打开数据目录**：在 100% 和 150% 缩放下分别点击设置页的 `Open Folder`，确认新开的 Explorer 窗口实际路径与 `SHINE_DATA_DIR` 设置的隔离目录一致，随后关闭测试窗口。
- [x] **开机自启验收（2026-11-26）**：Windows amd64（Build 28000，150% 缩放），Shine `017458c` 原生 Release（含空格隔离路径 `...\Shine AutoStart Test\shine.exe`），使用隔离 `SHINE_DATA_DIR`/`APPDATA`/`HOME`，已核对 WGC 原生截图。验收发现并修复了启动时未调用 `GetAutoStart()` 导致的外部修改失步（含 [TestAutoStartSyncsOnStartup](internal/state/system_proxy_test.go#L186) 回归及全量 race 通过）。复验确认：开启写入 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\Shine` 带双引号路径（`REG_SZ`）及 `config.json`；以注册表原样命令行拉起搭配新数据目录可正常启动并自动同步开关为开启；关闭后删除注册表项；外部删除后重开自动同步为关闭。未做真实 Windows 注销/重登，当前实现也不含旧路径校验或任务管理器 `StartupApproved` 检测。测试进程正常退出，临时产物与截图已清理，独立复核 `Run\Shine` 恢复不存在且 WinINet 系统代理注册表逐字节未变。
- [x] **Windows 完整网络验收**：真实桌面和浏览器上的系统代理即时生效已通过（见 1.3，本地 HTTP）；外部 TCP、托管 TCP 和托管 Named Pipe 的流量曲线及 WS 重连已通过真实内核无头联调。Windows 原生桌面下载流量曲线、代理测速、订阅更新/删除、YAML 保存、连接关闭和日志暂停/继续/清空均已通过。Unix Socket 实机验收留到 Phase 4 的 macOS/Linux 平台项。
  - [x] **Windows 原生桌面关闭连接及日志暂停、继续与清空（2026-11-26）**：Windows amd64（Build 28000，150% 缩放），Shine `28fc217` 原生 Release 托管官方 Mihomo `v1.19.34`（已校验 SHA-256）。隔离数据目录，HTTP 目标、控制器和 mixed 入口仅监听回环。已核对 11 张 WGC 原生截图；测试进程正常退出、监听端口释放，截图与临时产物已清理。系统代理和自启状态未变，未操作浏览器或 Sparkle。
    - **关闭连接**：经测试代理保持 3 条回环 HTTP 连接。详情抽屉的 `Close Connection` 只断开选中连接，另两条保持在线；`Close All` 断开余下两条。客户端套接字与 `/connections` 核对一致，界面最终 `Active` 为 0、`Closed` 为 3。
    - **日志清空**：`Clear` 将缓冲从 14 行降到 0，显示 `No log entries yet`；后续请求仍能产生并显示日志。
    - **日志暂停与继续**：独立回环 WebSocket 确认暂停期间内核产生两条新事件，日志面板没有变化。点击 `Resume` 后，新请求的日志正常出现，暂停期间的两条事件未补录。
  - [x] **Windows 原生桌面订阅更新、YAML 保存与删除（2026-11-26）**：Windows amd64（Build 28000，150% 缩放），Shine `28fc217` 原生 Release 托管官方 Mihomo `v1.19.34`（已校验 SHA-256）。使用隔离数据目录和虚构档案；订阅 HTTP 服务、控制器及 mixed 入口仅监听回环。逐张核对 6 张 WGC 原生截图；测试进程正常退出、监听端口释放，截图及临时产物已清理。未请求真实订阅，系统代理和自启状态未变，未操作浏览器或 Sparkle。
    - **更新**：回环服务只收到一次 GET。原档案 ID 保持不变，流量用量、到期日和 YAML 更新；控制器 `/rules` 和运行配置均确认新规则已生效。
    - **保存 YAML**：在编辑器中修改规则并点击 `Save YAML`，弹窗关闭，界面显示 `Saved` 和 `Config Reloaded`；档案 YAML、运行配置及核心规则均已更新。
    - **删除当前订阅**：远程档案卡片、记录及 YAML 文件均移除；剩余本地档案自动选中，`Applied: Fixture Local` 与核心规则一致。
  - [x] **流量 WS 自动化回归（2026-11-25）**：[回环测试](internal/state/streams_test.go#L18)覆盖首次握手返回 HTTP 503、连接建立后断开两种情况。重连后当前速率和历史记录继续更新；停止流后关闭连接、丢弃排队样本，观察超过一个重试周期未再次拨号。Windows 和 WSL/Linux 各通过 5 轮竞态测试，Windows 全量竞态测试通过。此项不替代真实内核或原生桌面验收。
  - [x] **真实 Mihomo 流量 WS 联调（2026-11-25）**：Windows amd64（Build 28000），Shine `0.1.0` 原生 `-tags vivahead` 构建（1080 × 700），外部 TCP 模式连接官方 Mihomo `v1.19.34` Windows amd64（已校验 SHA-256）。用回环中继仅切断 `/traffic` 并让第一次重试收到 HTTP 503；解除故障后 Shine 自动重连，同一 Mihomo 进程的 `/version` 持续可用，内存、日志和连接三个 WS 流未断。断线前后各经 Mihomo 下载 1.5 MiB 本地 HTTP 数据，截图确认侧栏速率和曲线恢复更新。点击 `Stop Core` 后所有流关闭，观察 3 秒未再拨号，外部内核仍能响应。已清理测试进程和临时文件，未操作系统代理、浏览器或 Sparkle。
  - [x] **托管 TCP / Named Pipe 流量 WS 联调（2026-11-25，同上环境）**：使用临时 `-overlay` 无头构建和独立管道名，仅在 PID 校验和握手成功后从客户端关闭 `/traffic`，未修改拨号、校验或重连逻辑。TCP 和 Named Pipe 分别在 2.03 秒、2.04 秒后以原传输方式连回同一 Mihomo 进程；Named Pipe 未回退到 TCP，内存、日志和连接三个 WS 流未断。每种模式在断线前后各经 Mihomo 下载 1.5 MiB 本地 HTTP 数据，截图确认侧栏速率和曲线恢复。点击 `Stop Core` 后原托管子进程退出。已清理测试进程和临时产物，未操作系统代理、浏览器或 Sparkle；此项不替代原生桌面验收。
  - [x] **Windows 原生桌面下载流量曲线（2026-11-25）**：Windows amd64（Build 28000，150% 缩放），隔离的 Shine `0.1.0` 原生 Release 托管官方 Mihomo `v1.19.34`（已校验 SHA-256）。经测试实例的 mixed 端口下载 4 MiB 回环 HTTP 数据。用 Windows Graphics Capture 仅捕获测试窗口，核对四帧：空闲时速率和累计为零、曲线平直；下载中显示 `416.0 KB/s`，累计由 `1.1 MB` 增至 `1.9 MB`，蓝色曲线抬升并延伸；结束后速率回到 `0 B/s`，保留 `4.0 MB` 累计值和历史波峰。测试进程已退出，临时产物已清理；未操作系统代理、自启动、浏览器或 Sparkle。
  - [x] **Windows 原生桌面代理测速（2026-11-25）**：Windows amd64（Build 28000，150% 缩放），隔离的 Shine `0.1.0` 原生 Release 托管官方 Mihomo `v1.19.34`（已校验 SHA-256），使用回环 TCP 控制器和仅绑定回环的 HTTP 测速服务。核对原生截图及控制器测速历史：在 `LoadBalance` 组点击 `Local-A` 卡片后，A 显示 `241 ms`、B 保持 `66 ms`；整组测速期间显示加载指示且按钮禁用，结束后提示 `Tested 2 nodes`，两张卡片均显示 `821 ms`；让 A 的请求超时后，A 显示 `--` 并提示 `Timeout / unreachable`，B 保持 `821 ms`。全程未点 `Refresh`。测试进程已退出、监听端口已关闭、临时产物已清理；未操作系统代理、自启动、浏览器或 Sparkle。
- [x] **故障与恢复**：系统代理恢复、强制退出后重开、外部修改保护、托管 TCP 故障恢复、快速切换订阅与内核拒绝重载均已通过原生桌面验收；其余故障路径与跨会话隔离已通过自动化回归补齐。
  - [x] **自动化故障回归补齐（2026-11-26）**：Windows amd64（Build 28000）、Go `1.27.0`、Viva `v0.6.8`。全部使用假注册表/日志、临时目录、回环 HTTP/WS 夹具和本机 GUID 测试管道，未改真实 WinINet、自启动、浏览器或 Sparkle；自动化验证不替代实机项。各项定向 Windows 竞态测试 20 轮，以及全量 `go test -race -count=1 ./...`、`go test -count=1 ./...`、`go vet ./...` 与 `viva vet` 均通过，已全部提交至本地 `master`：
    - **系统代理中断写入与监听校验竞争**：[TestRecoverPendingWrite](internal/sys/proxy_controller_test.go#L93) 覆盖 5 个中断/外部冲突/恢复失败重试场景；[TestSystemProxyRechecksCoreAfterListenerVerification](internal/state/system_proxy_test.go#L258) 覆盖监听校验期间核心退出或同 PID 换会话后拒绝接管（`bb32f73`）。
    - **托管 Named Pipe 占用与重试**：[TestManagerRejectsOccupiedNamedPipeAndRetries](internal/mihomo/manager_ipc_windows_test.go#L30) 验证外进程占管时做 PID 校验、不发送 HTTP 请求、不终止占位进程，释放后原路径重试启用 IPC 会话（`65ec9c5`；不改变现有合法子进程的 TCP 回退策略）。
    - **首次启动等待就绪时取消**：[TestCancelStartStopsCoreThatBecameReady](internal/state/system_proxy_test.go#L430) 覆盖原本无 `work/config.yaml` 时写入后取消，确认删除本次暂写文件、不留子进程或控制器会话、不标已生效且保留偏好不接管系统代理（`1e41820`）。
    - **删除当前档案后回退被内核拒绝**：[TestDeleteActiveProfileKeepsAppliedWhenFallbackRejected](internal/state/profile_apply_test.go#L303) 及 [main_test.go](main_test.go#L206) 确认删除与回退选中正常、明确报告应用失败，并保持上次已确认生效的配置和运行文件不变（`eaab4eb`）。
    - **订阅更新失败重试与剩余分支**：[TestSubscriptionUpdateRetriesAfterDownloadFailure](internal/state/profile_apply_test.go#L352)（HTTP 503 失败保留旧值、重试成功同 ID 重载）、[TestSubscriptionUpdateRejectsInvalidYAML](internal/state/profile_apply_test.go#L487)（HTTP 200 坏 YAML 与空映射拒绝后保留原档案与元数据且不重载，随后重试有效配置成功）、[TestSubscriptionUpdateInactiveProfileDoesNotReloadCore](internal/state/profile_apply_test.go#L593)（未选中档案失败后重试成功，仅更新该档案，不改选中项也不触发内核重载）（`41f45cf`）。
    - **跨会话回调与 WebSocket 隔离**：[TestOldProxyDelayCompletionDoesNotAffectNewSession](internal/state/streams_test.go#L98) 以单节点测速成功/失败为代表，验证共享保护拦截旧会话迟到 REST 操作回调（共享于模式切换、选节点、单节点/组测速与关闭全部连接）；[TestWebSocketStreamsIsolateSessions](internal/state/streams_test.go#L166) 覆盖 `/traffic`、`/memory`、`/connections`、`/logs` 切换会话时清除旧流量/内存/连接缓冲、拒绝取消后的迟到回调、保留切换前已入队日志历史，且旧连接关闭后不再重连（`4d755df`）。
  - [x] **Windows 原生桌面快速切换订阅与重载拒绝（2026-11-26）**：Windows amd64（Build 28000，150% 缩放），Shine 原生 Release 托管官方 Mihomo `v1.19.34`（已校验 SHA-256），控制器和 mixed 入口仅绑定回环。用本地虚构档案，在实际窗口以约 80 ms 间隔激活 Beta、Gamma；最终 `Selected`、`Applied` 和控制器 `/rules` 均确认 Gamma。激活含非法规则类型的 Rejected 后，Mihomo 返回 HTTP 400，界面显示 Rejected 已选中、`Applied: Profile Gamma · Apply failed`；核心规则仍为 Gamma，`work/config.yaml` 哈希不变。再次激活 Gamma 后恢复正常。原生快切核对的是最终状态；跳过过时请求由[自动化回归](internal/state/profile_apply_test.go#L217)确定性验证。已核对 WGC 原生截图，测试进程正常退出、监听端口释放，截图及临时产物已清理；未请求真实订阅，未操作系统代理、自启动、浏览器或 Sparkle。
  - [x] **Windows 原生桌面托管 TCP 故障恢复（2026-11-25）**：Windows amd64（Build 28000，150% 缩放），隔离的 Shine `0.1.0` 原生 Release 和官方 Mihomo `v1.19.34`（已校验 SHA-256）。同一窗口内完成以下四项，核对原生截图、端口归属和进程状态。测试进程均已退出，临时产物已清理；未操作系统代理、自启动、浏览器或 Sparkle。
    - **启动失败**：无效可执行文件触发 `Error`，界面显示启动错误且无内核 PID；换回官方内核后点击 `Start Core`，不重开 Shine 即恢复 `Running`。
    - **控制端点占用**：独立回环监听持有控制端口，Shine 等待就绪超时并报告对端 PID 不匹配。占位监听仍由原进程持有且可接受新连接；释放端口后重试成功。
    - **运行中内核意外退出**：仅终止测试内核并注入退出码 `42`；界面转为 `Stopped`、清除旧 PID 和版本，并显示退出告警。手动启动后，新 PID 恢复 `Running`。
    - **停核后立即重启**：点击 `Stop Core` 后确认旧进程已退出，原生界面显示 `Stopped` 和 `Stop method: Forced`；距点击停止约 0.17 秒点击 `Start Core`，新 PID 在原端口启动，界面显示 `Running`，`/version` 响应正常。
- [x] **验收后分发（2026-11-26）**：Windows amd64（Build 28000，150% 缩放），基于 `017458c` 以 `viva package --target windows --arch amd64 --format zip --no-sign -o build` 产出未签名 Windows 便携测试包 `build/shine-0.1.0-windows-amd64.zip`（5.01 MiB / `5,255,187 B`，SHA-256 `5ee47dadaf662e2522cf92a681b035d7bb1bac8fd09beb29cd9f1ca6b4366689`；内含单文件 `shine.exe` 11.53 MiB，PE 静态导入表仅依赖 `kernel32.dll`）。在同机隔离环境中以裁减 `PATH`（仅保留系统目录，已断言 `go`/`viva`/`mihomo` 不可达）与全新 `USERPROFILE`/`APPDATA`/`LOCALAPPDATA`/`TEMP`（不设 `SHINE_DATA_DIR`）解压首启（未在独立无 Go/Viva 的虚拟机或裸机复测）：自动创建 `%APPDATA%\shine` 及子目录，Settings 页路径一致；缺失内核时 `Auto Detect` 提示 `Not Found` 并指向 `cores` 目录、`Start Core` 进入 `Error` 且不残留 `work/config.yaml` 或子进程；手动放入官方 Mihomo `v1.19.34`（已校验 SHA-256）至 `%APPDATA%\shine\cores\mihomo.exe` 后，`Auto Detect` 检出并填回路径，改用空闲回环 `Mixed Port` 保存并启动，经 Named Pipe `\\.\pipe\shine-mihomo` 进入 `Running · v1.19.34`、经 mixed 端口访问回环 HTTP 返回 200，`Stop Core` 与窗口退出均干净收敛。已核对 6 张 WGC 原生截图，临时目录、脚本、测试内核与截图已清理，独立复核 `Run\Shine` 不存在且 WinINet 代理注册表未变，未操作浏览器或 Sparkle。正式安装包和应用更新留到 Phase 4。

## Phase 2：配置基础与 Sparkle 核心体验

**实机基线（2026-11-26 至 27）**：Windows amd64（150% 缩放，144 DPI），基于 `017458c` 的 Phase 2 工作树构建原生 Release（Viva `v0.6.8`，实流量复验用 Go `1.27.0`），托管官方 Mihomo `v1.19.34` Windows amd64（已校验 SHA-256），不是 Phase 1 的便携 ZIP。数据目录与测试监听隔离；配置验收核对了 19 张 WGC 原生截图，实流量复验另核对了 6 张。测试进程、监听和临时文件已清理；WinINet、自启动项、宿主 Mihomo 及原有 ZIP 未变。

### 2.1 配置合并规则（DNS、Sniffer、TUN 的前置项）

- [x] 托管模式优先级从低到高：**订阅原始 YAML → 全局覆写 → 当前订阅绑定的覆写 → 用户显式设置 → Shine 托管字段**。同层按指定顺序应用，重复绑定去重；未显式设置的 UI 字段继承下层值。实机修正了继承状态显示，确认继承 `Global` 后能切回 `Rule`。覆写管理界面留到 Phase 3。
- [x] 映射递归合并，列表和标量默认整体替换，显式 `null` 删除非保留字段，支持覆写替换、前置和追加。自动化与隔离实机确认托管控制器地址、IPC 路径、密钥及入口端口不被覆写。
- [x] 复用 1.3 的串行应用和失败回退。自动化覆盖冲突优先级、列表替换、字段删除、坏 YAML 和连续切换；实机分别触发坏覆写 YAML 和 Mihomo HTTP 400，确认核心仍使用上次生效的规则，运行配置字节不变。

### 2.2 高频交互

- [x] **侧边栏**：原生拖拽排序、右键隐藏、设置页恢复显隐与重置通过；自动化覆盖旧配置迁移、持久化重读及新增 TUN 卡片不打乱旧顺序。
- [x] **代理页**：原生选择节点、单节点测速、定位选中节点、全部展开/折叠和过滤不可用节点通过。
- [x] **订阅页**：原生打开与另存对话框均验证取消、重开、确认只执行一次；导出与源文件字节一致。验证右键复制链接、YAML 查找替换、计划设置及后台更新；1 分钟计划触发刷新后内容更新，但计划不被订阅响应覆盖。自动化覆盖下载去重、失败保留旧档案及手动保存的刷新间隔（含 `Off`）。
- [x] **通知遮挡修复**：原生窗口两条通知同时显示时，档案菜单仍可打开并点击 `Edit YAML`。合法 YAML 可保存，非法 YAML 的 `Save Failed` 不遮住 `Cancel` 或 `Save YAML`，可点击关闭通知。排程校验通知、自动消失和最小尺寸布局由自动化覆盖，未做原生复验。
- [x] **原生补测 4/4（2026-11-27）**：Windows amd64（150% 缩放，144 DPI），Shine `c150db0` 原生 Release，托管官方 Mihomo `v1.19.34`。使用隔离数据目录和回环监听，已逐张核对 7 张 WGC 原生截图。测试进程、监听、浏览器测试标签及临时产物已清理；WinINet、自启动、默认浏览器设置、宿主 Mihomo 和原有 ZIP 均未改动。
  - **拖放导入**：代理页打开时，通过 Windows OLE `CF_HDROP` 从原生测试拖拽源向 Shine 窗口拖入含中文文件名的 `.YaML`。界面切到订阅页，只新增一个本地档案，落盘 YAML 与源文件逐字节一致，活动档案未变。
  - **打开 HomeURL**：从远程档案右键菜单点击 `Open Home Page`。回环服务收到默认 Chrome 发出的顶层页面请求和加载完成回调；核对测试标签的标题与 URL 后，仅关闭该测试标签。
  - **侧边栏跨进程持久化**：把 Profiles 拖到首位、隐藏 TUN 卡片。完整退出后用同一隔离数据目录启动新进程，原生布局和配置均保留顺序与显隐；在设置页重新显示 TUN 后，它回到保存的第 3 位。未启用 TUN。
  - **大 YAML 编辑**：打开约 2.4 万行（1,176,112 B）的非活动档案，查找并定位第 24,003 行的唯一标记，替换、保存后重新打开确认新标记；逐字节核对只有预期替换。单次原生驱动中，打开和保存各约 0.3 秒，输入并定位约 1 秒；未将大文件应用到内核。

### 2.3 DNS 与 Sniffer（配置规则通过后）

- [x] **DNS 配置与实流量（2026-11-27，托管回环 TCP 控制器）**：DNS 字段和顶层 Hosts 按合并规则应用。向 Mihomo 发送实际 UDP A 查询：`redir-host` 从回环上游返回 `192.0.2.41`；Hosts 从继承到覆盖再恢复为 `192.0.2.17 → 192.0.2.18 → 192.0.2.17`，均未查询上游。`fake-ip` 返回 `198.18.0.4`，未查询上游；过滤名单域名仍从上游返回 `192.0.2.43`。恢复 `redir-host` 后，原 Fake-IP 域名从上游返回 `192.0.2.42`。
- [x] **Fake-IP 映射清空实流量补测（2026-11-27，同上环境）**：内存模式（`profile.store-fake-ip: false`）和磁盘模式（`true`，确认已生成 `cache.db`）均通过。此前已确认真实内核的 `POST /cache/fakeip/flush` 返回 HTTP 204；本次仅由 DNS 页原生 `Flush Fake-IP` 按钮触发清空，并核对了清空前后共 4 张 WGC 截图。
  - **清空前**：实际 UDP A 查询稳定返回 `A → 198.18.0.4`、`B → 198.18.0.5`。SOCKS5 仅传 IPv4 地址，HTTP Host 为 `127.0.0.1`，Sniffer 关闭；两条连接均命中各自域名规则并收到回环源站响应。
  - **清空后**：不重新查询 DNS，直接重连两个旧地址。两种模式共 4 次重连全部被重置，内核逐次报告 `fake DNS record … missing`，请求未达源站；经同一 SOCKS5 入口访问 `127.0.0.1` 的对照仍返回 HTTP 200。
  - **重建映射**：逆序查询 B、A 后，分别分配到 `198.18.0.4`、`198.18.0.5`，两条连接均按交换后的域名规则命中并恢复源站响应。每轮清空前后内核 PID 和运行配置字节不变。磁盘模式只验证同一进程内的映射清空，未验证重启后的行为。
- [x] **Sniffer 实流量（2026-11-27，同上环境）**：配置支持总开关、HTTP/TLS/QUIC 和 `force-domain` / `skip-domain`。SOCKS5 只提供目标 IPv4 地址；托管开启和恢复继承后，核心从 HTTP Host、TLS SNI 和 QUIC ClientHello 得到域名，连接命中 `DOMAIN → SNIFF-ROUTE`。托管关闭后 `sniffHost` 为空，相同流量命中 `IP-CIDR → DIRECT`。四轮共 12 次连接均得到回环源站响应，QUIC 验证了实际握手和回显（非 HTTP/3）。未启用 TUN。

### 2.4 Windows TUN（单独验收）

- [x] **权限方案**：首版仅覆盖 Windows 托管内核。已实测 Shine UI 保持普通权限，经 Named Pipe 跟踪提权 Mihomo 的状态；正常退出或仅强退 UI 后，守护进程和 Mihomo 均被清理。普通桌面和安全桌面的 UAC 同意与拒绝均已验证，首版不引入 Windows Service。
- [x] **TUN 页面及侧边栏快捷开关**：启用、`stack`（`system` / `gvisor` / `mixed`）、`device`、MTU、`auto-route`、`strict-route`、`dns-hijack`。`tun.enable` 由 Shine 托管，默认关闭，不因导入订阅或覆写自动启用（自动化已覆盖）；UI 区分期望值与实际状态。三个栈及启用、关闭、失败状态均已原生实测，`system` / `mixed` 逐一通过侧边栏开关补验。
- [x] **发布条件**：分轮实测覆盖实际转发、Windows 系统 DNS 接管、拒绝提权、启用失败、关闭 TUN、停核和异常退出；在被测路径中，默认路由和 DNS 能恢复，未留下持续断网。Windows Sandbox 中运行的原生构建可作为验收环境，无需在物理机另行重跑。启用失败和显式 `Stop Core` 来自较早的宿主机隔离构建，未在 `ca22fe8` 重跑。

**宿主机隔离验收与状态修复复验（2026-11-27）**：Windows amd64（Build 28000，150% 缩放），以 `0dbe174` 加本次 TUN 修复构建的原生 Release，托管官方 Mihomo `v1.19.34`（已校验 SHA-256）。使用隔离数据目录、回环测试服务和临时 `198.18.246.0/30` 网段；DNS 劫持仅针对测试对端的 UDP 53，未接管默认路由或系统 DNS。逐张核对最终构建的 8 张 WGC 原生截图。

- **权限、状态与转发**：Shine 保持普通权限，仅测试侧车提权；窗口显示选用 Named Pipe，系统返回的管道服务端 PID 与侧车一致。TUN 页与侧边栏在核心确认开启后显示 `Active` / `Active · gVisor`，8 秒后仍与 `/configs` 一致。绑定 TUN 源地址的真实 TCP 请求取到本地测试响应，发往 TUN 对端的 UDP DNS A 查询到达回环解析器并返回预期记录。
- **启用失败**：用无效的 `tun.dns-mode` 分别验证启动和热重载。期望值仍为开启，`/configs` 报告 TUN 关闭，核心继续运行；页面显示 `Failed` 和持久错误说明，并弹出 `TUN Enable Failed`，热重载不再误报 `Config Reloaded`。
- **关闭、停核与清理**：关闭 TUN 后显示 `Inactive`，独立核对侧车 PID 不变、配置与实际状态均为关闭。重新启用后点击 `Stop Core`，侧车退出，临时网卡及路由消失。此前同一隔离场景也验证过仅终止测试侧车后的恢复，最终构建未重跑该路径。测试进程、监听、临时构建及截图已清理；宿主机网卡、路由、DNS、WinINet、自启动和原有 Mihomo 均与验收前一致。
- **自动化回归**：[TUN 状态测试](internal/state/phase2_test.go#L310)覆盖控制器先就绪、启动期间改为关闭，以及查询缺少字段或不可用时提示 `TUN Status Unverified`。全量 `go test -count=1 ./...`、`internal/state` 与 `internal/mihomo` 的竞态测试、`go vet ./...` 和 `viva vet` 均通过。

**Windows 沙盒补验（2026-11-28）**：原生 Release，托管官方 Mihomo `v1.19.34`。UAC 策略仅在临时沙盒内设置，验证的是普通桌面上的真实 UAC 提示，未验证安全桌面。宿主 UAC 与网络设置未改动，测试沙盒和临时产物已清理。

- **UAC 延迟同意通过**：旧版将弹窗等待计入 Shine 的 10 秒启动预算，晚点同意会超时。修复后 Shine 等待 UAC 选择不设截止时间，同意后仍分别限时等待内核就绪（8 秒）和 TUN 激活（5 秒）。实测等待 **175.4 秒**后点「是」，Shine 保持普通权限，仅 Mihomo 侧车提权；截图确认界面显示 `Active · gVisor`，回环控制器 `/configs` 返回 `tun.enable: true`。[等待回归测试](internal/state/phase2_test.go#L286)覆盖无截止时间和取消传递；修复后全量 Go 测试、`go vet` 和 `viva vet` 通过。
- **UAC 拒绝通过**：点「否」后显示 `TUN Elevation Canceled` 和 `Actual (Core): Failed`，保留开启的期望值，原运行配置恢复，无侧车残留，路由和 DNS 未变。
- **Auto Route / Strict Route**：开启 Auto Route 时，系统选中 TUN 路由，普通 TCP HTTP 请求实际经过测试代理；关闭后默认路由回到原网卡。Auto Route 开启时，Strict Route 阻断本次受控的非 TUN UDP/53 探针，显式查询 TUN DNS 仍正常；强制退出测试侧车后，网卡、路由、DNS 设置和探针均恢复。该测试不证明 Strict Route 能阻断所有类型的流量。

**系统 DNS 对照复验（2026-11-28，Windows Sandbox `28000.2956`）**：原生 Release + 官方 Mihomo `v1.19.34`，未预先修改沙盒网卡的 DNS 设置。

- **未启动 Shine / Mihomo**：沙盒已有 7 条 `dnsrslvr.dll` 崩溃记录（`0xC0000005`）。未经 Windows DNS 客户端、直接发往回环测试解析器的 UDP 查询返回 `192.0.2.123`；`Resolve-DnsName -Server 127.0.0.1` 查询测试域名却报 RPC `1722`，运行内核但关闭 TUN 时仍可复现。部分公共域名可正常解析。
- **TUN 开启**：关闭和开启两次启动的原生界面分别显示 `Inactive` 和 `Active · gVisor`（Auto Route 开、Strict Route 关），TUN 网卡的 DNS 为 `198.18.0.2`。直接发往该地址的 UDP 查询到达测试解析器并返回 `192.0.2.123`；不指定服务器的 `Resolve-DnsName` 报 `1722`，Winsock 默认解析报 `11002`，测试解析器均未收到对应查询。
- **退出与结论**：退出后 IPv4 默认路由和网卡 DNS 设置均回到基线，公共域名可解析；沙盒和临时文件已清理，宿主设置未改动。沙盒的 DNS 客户端在应用启动前已异常，现有结果不足以认定 Shine 有缺陷，也不能算系统 DNS 接管通过。该次环境阻塞的结果与下方 2026-11-30 在健康沙盒中的通过结果分开记录。

**仅强退 UI 的清理复验（2026-11-30，Windows Sandbox `28000.2956`）**：Windows amd64 原生 Release（对应 [TUN 守护进程](internal/mihomo/guard_windows.go) 提交 `fba51f8`），托管官方 Mihomo `v1.19.34`（已校验发布包 SHA-256）。

- **强退前**：在沙盒普通桌面批准真实 UAC；Shine UI 保持普通权限，守护进程和 Mihomo 提权，Named Pipe 服务端 PID 与 Mihomo 一致。截图和 `/configs` 均确认 TUN 已启用（gVisor、Auto Route 开、Strict Route 关，SysProxy 关）。`ShinePhase24` 网卡为 Up，新增经 `198.18.0.2` 的 IPv4 默认路由，TUN 网卡 DNS 同为 `198.18.0.2`。
- **强退后通过**：只强制结束 Shine UI，不重开 Shine、不手动关 TUN，采样期间保持沙盒运行。**3.1 秒和 15 秒**两次采样均确认原守护及 Mihomo 已退出、控制器不再监听，网卡、默认路由和网卡 DNS 设置恢复测试前基线。修复前的同类测试在 15 秒时仍有原 Mihomo 和 TUN 网络状态残留。
- **范围**：已关闭测试沙盒并清理临时产物；宿主物理网卡的默认路由、DNS、WinINet 和 UAC 快照前后一致。本轮不覆盖系统 DNS 解析或安全桌面 UAC。

**系统 DNS 接管与恢复通过（2026-11-30，全新 Windows Sandbox `28000.2956`）**：使用 `ca22fe8` 构建的 Windows amd64 原生 Release 和官方 Mihomo `v1.19.34`（发布包 SHA-256 与 GitHub 元数据一致）。未预先修改沙盒网卡的 DNS 设置。

- **启动前基线**：沙盒重启前后均在未启动 Shine / Mihomo 时验证：`Resolve-DnsName -Server 127.0.0.1` 返回 `192.0.2.123`，回环解析器收到同名 A 查询；不指定服务器可解析 `example.com`。未观察到 `dnsrslvr.dll` 崩溃。
- **TUN 开启后的系统查询**：在沙盒普通桌面批准真实 UAC，Shine UI 保持普通权限，Mihomo 提权。核对原生截图和 `/configs`，确认 TUN 已启用（gVisor、Auto Route 开、Strict Route 关、SysProxy 关），TUN 网卡 DNS 与新增 IPv4 默认路由的下一跳均为 `198.18.0.2`。`Resolve-DnsName` **未指定 DNS 服务器**，对唯一的 `tun-b2d1e519611745de812721e42c387bab.shine.invalid.` 执行 A 查询，返回 `192.0.2.123`；Mihomo 的回环上游 `127.0.0.1:15353` 记录了同名 A 查询。
- **正常退出与恢复**：在沙盒仍运行时正常关闭 Shine，Mihomo 退出且控制器停止监听，TUN 网卡消失，默认路由、网卡 DNS 和 WinINet 回到启动前的状态。默认 DNS 可解析 `example.net`，显式查询回环解析器的系统请求再次返回预期地址，解析器也收到同名查询。已关闭沙盒并清理临时产物；宿主物理网卡的默认路由、DNS、WinINet 和 UAC 快照前后一致。安全桌面 UAC 在独立轮次验证。

**安全桌面 UAC 同意与拒绝通过（2026-11-30，全新 Windows Sandbox `28000.2956`）**：使用 `ca22fe8` 构建的 Windows amd64 原生 Release 和官方 Mihomo `v1.19.34`。仅在沙盒内启用 UAC，保留 `PromptOnSecureDesktop=1`。两次均核对真实 `shine.exe` 的 UAC 提示截图；普通权限探针在提示期间无法打开当前输入桌面（Win32 `5`），处理后重新读到 `Default`。

- **延迟同意**：提示出现后等 **36.3 秒**再点「是」，没有超时。Shine UI 保持普通权限，守护进程和 Mihomo 提权；原生界面显示 `Active · gVisor`，`/configs` 确认 `tun.enable: true`。正常关闭 Shine 后，守护进程和 Mihomo 均退出，控制器停止监听，TUN 网卡消失，默认路由和 DNS 设置回到启动前。
- **拒绝**：独立启动后点「否」，Shine 保持运行和开启的期望值，实际状态显示 `Actual (Core): Failed`，并提示 `TUN Elevation Canceled`。未启动守护进程或 Mihomo，没有控制器监听，网卡、默认路由和 DNS 设置未变化。
- **范围**：已关闭本轮沙盒并清理临时产物。宿主物理网卡的默认路由、DNS、WinINet 和 UAC 快照前后一致。本轮只验证安全桌面提权路径，转发和系统 DNS 另行记录。

**侧边栏快捷开关与 `system` / `mixed` 栈通过（2026-11-30，全新 Windows Sandbox `28000.2956`）**：Shine `ca22fe8` Windows amd64 原生 Release，托管官方 Mihomo `v1.19.34`。使用沙盒默认管理员会话，未修改 UAC 或预设网卡 DNS；本轮不重跑提权场景。

- **原生交互**：在 TUN 页分别选 `system` / `mixed` 并点 `Save & Apply`，保存不自动启用 TUN。每个栈均用侧边栏快捷开关开启再关闭；核对 6 张原生截图，侧边栏分别显示 `Active · System` / `Active · Mixed`，关闭后回到 `Off`；TUN 页的实际状态和 `/configs` 一致，开启时核心报告的栈与所选一致。
- **两栈实流量**：Auto Route 开，Strict Route 和 SysProxy 关。两轮的目标选路均指向 Up 状态的 `ShineStackTest` 网卡；未显式指定代理的 TCP 请求经 TUN 和 Mihomo 到达回环 HTTP 夹具，收到与夹具日志吻合的唯一标记。夹具初测不支持 Mihomo 的 HTTP CONNECT，修正夹具后两栈均通过，应用和内核构建未变。两栈的 `Resolve-DnsName` 均未指定服务器，返回 `192.0.2.123`，回环上游 `127.0.0.1:15353` 收到对应的唯一 A 查询；直接发往 TUN DNS 的 UDP 查询也通过。
- **关闭与退出**：两次关闭均保持同一 Mihomo PID 和创建时间，TUN 网卡消失，默认路由、网卡 DNS 和 WinINet 恢复到启动前；回环系统 DNS 对照通过。随后正常关闭 Shine，确认 Mihomo 和测试夹具退出、控制器及测试监听关闭，网络基线仍一致。测试沙盒与临时产物已清理；宿主物理网卡的默认路由、DNS、WinINet 和 UAC 快照前后一致。

## Phase 3：进阶定制、资源管理与内核运维

- [x] **Override**：新建/导入 YAML 覆写，可全局生效或绑定订阅，支持排序；直接复用 2.1 规则。显示实际送给内核的生效配置与差异（Viva `ui/codeeditor.DiffView`），默认遮盖控制器密钥和代理凭据。
  - [x] **实现与自动化/无头回归（2026-12-05，`80a085d`，Viva `v0.6.12`）**：补齐 Clash Party 兼容的 YAML 覆写语法（`key!` 强制覆盖、`+key`/`key+` 列表前后插入、`<key>` 字面键名与 `null` 删除）、远程 URL/本地文件/拖入导入（默认不全局启用）、全局及订阅级覆写绑定与上下排序，以及基于 `codeeditor.DiffView` 的并排/统一生效配置差异视图（默认遮盖控制器 `secret`、认证、节点密码/UUID 与 provider 凭据）。同期修复了 Viva `codeeditor.View` 双 Hit 导致的输入行重影、多行输入失效、无光标及无法拖选复制注释问题。`go vet ./...`、`go vet -tags vivadev ./...`、`viva vet`、全量 `go test -count=1 ./...` 及 `-tags vivahead` 深浅色布局与命名检查均通过。
  - [x] **Windows 沙箱实机与真实内核验收（2026-12-05，Windows Sandbox `26100` + 官方 Mihomo `v1.19.34`）**：在真实 GPU 原生窗口完成远程 URL 导入（默认不全局启用）、新建空白覆写、多行 YAML 编辑与中文拼音 IME 候选框/光标核对、保存落盘、`codeeditor.DiffView` 并排差异与凭据遮盖（`password: '***'`）核对，以及全局启用后真实 Mihomo `/configs` 热重载至 `log-level: debug`（本地文件选择弹窗未在本轮脚本内点击）。
- [x] **Resources**：展示 Proxy Providers 与 Rule Providers、节点/规则数和更新时间，支持单项刷新（`/providers/proxies`、`/providers/rules`）。GeoIP / GeoSite / GeoLite / ASN 的状态单独获取和展示；`POST /configs/geo` 只触发更新，不能当作状态查询。
  - [x] **实现与自动化/无头回归（2026-12-05，`fa2379d`）**：新增「外部资源」页与侧边栏卡片，展示 Proxy Providers（节点数、用量/到期、更新时间、单项刷新）与 Rule Providers（规则数、行为/格式、更新时间、单项刷新）；独立扫描托管工作目录展示 GeoIP / GeoSite / GeoLite / ASN 本地状态（外部控制器模式下标注为未知），`POST /configs/geo` 仅由按钮触发更新并在完成后独立重扫磁盘。`go vet ./...`、`viva vet`、全量 `go test -count=1 ./...` 及 `-tags vivahead` 深浅色检查通过。
  - [x] **Windows 沙箱实机与真实内核验收（2026-12-05，Windows Sandbox `26100` + 官方 Mihomo `v1.19.34`）**：原生窗口展示真实 Proxy Provider（`SandboxSub`，2 个节点）与 Rule Provider（`SandboxRules`，3 条规则）及更新时间，点击单项「更新」均触发真实 Mihomo 拉取并回显「刚刚」与成功提示；GeoIP / GeoSite / GeoLite / ASN 独立读取 `work/` 目录展示状态，「更新 GEO」单独触发 `POST /configs/geo`。
- [x] **内核下载与切换**：先支持 GitHub Release，Alpha 显式选择。按平台与架构匹配产物，从上游发布元数据获取 SHA-256，缺失或不匹配时不启用。下载与生效分开；新内核通过真实控制器就绪检查后才提交切换，失败时保留或回退旧内核及配置。验收覆盖校验失败、下载中断和新内核起不来。
  - [x] **实现与自动化/无头回归（2026-12-05，`fa2379d`）**：在「内核设置」页实现 GitHub Release 正式版/显式 Alpha 检查与流式下载（支持进度条与取消），按平台/架构匹配产物并强制校验上游元数据 `sha256:` 摘要，缺失、不匹配或中断时拒绝启用并清理暂存目录；下载与生效分离，切换时启动候选内核通过真实控制器就绪检查后才提交 `BinaryPath`，失败时保留原配置并在旧内核原在运行时自动回退拉起。单测覆盖校验失败、下载中断/取消与真 `Manager` 坏内核回退，全量 `go test -count=1 ./...` 及 `-tags vivahead` 检查通过。
  - [x] **Windows 沙箱实机与真实内核验收（2026-12-05，Windows Sandbox `26100` + GitHub Releases）**：在原生窗口实测查询正式版 `v1.19.34` 与显式 Alpha 元数据（含上游 `sha256:` 摘要），直连 GitHub 下载并校验 `mihomo-windows-amd64-compatible-v1.19.34.zip` 落盘 `mihomo-v1.19.34.exe`（下载后 `binary_path` 保持为空未自动生效）；点击「切换并验证」通过命名管道 IPC 控制器 `/version=v1.19.34` 就绪检查后提交切换；随后切换损坏的 `mihomo-alpha-broken99.exe`，实测报错并自动回退拉起原 `v1.19.34` 内核，原路径与运行态保持完好。
- [x] **内核运维**：补独立 HTTP / SOCKS / Redir / TProxy 端口、`bind-address`、认证凭据、定时内存回收、可选崩溃自动重启。重启复用 Phase 1 的进程状态与代理恢复逻辑，避免持续失败时反复接管系统代理。
  - [x] **实现与自动化/无头回归（2026-12-05，`2dc9ab7`）**：在「内核设置」页与 Layer 4 合并中补齐独立 HTTP / SOCKS / Redir / TProxy 端口、`bind-address` 与 `authentication`（支持 `user:pass` 格式校验、留空继承与填 `0` 显式禁用，生效配置预览默认遮盖凭据）；补齐手动与定时 `PUT /debug/gc` 内存回收及可选崩溃自动重启（复用 Phase 1 进程生命周期与系统代理恢复，启动失败不接管代理，短时连续崩溃延迟代理接管直到稳定窗口通过，达上限自动熔断）。单测与 `-tags vivahead` 深浅色检查均通过。
  - [x] **Windows 沙箱实机与真实内核验收（2026-12-05，Windows Sandbox `26100` + 官方 Mihomo `v1.19.34`）**：原生窗口保存独立 HTTP `7891`、SOCKS `7892`、`bind-address: 127.0.0.1` 与认证凭据 `shineuser:shinepass` 后热重载至真实 Mihomo，`/configs` 确认生效且直连 `127.0.0.1:7891` 未认证返回 `HTTP 407`；确认 Mihomo 需在 `log-level: debug` 启动时才挂载 `PUT /debug/gc`，据此补充了 404 提示并在 `debug` 重启后实测「立即回收内存」返回成功；开启崩溃自动重启并启用系统代理（WinINet `ProxyEnable=1`）后强杀真实 `mihomo` 进程（PID `8596`），实测 1s 退避自动拉起新进程（PID `8532`）并恢复系统代理，正常关闭窗口后内核退出且 WinINet 恢复为 `0`。
- [x] **连接与系统代理**：连接表头按下载量、上传量、实时速率、连接时长、主机名排序，显示单连接实时速率；PAC 脚本模式与本地 PAC HTTP 服务复用 Phase 1 的系统代理恢复逻辑，验收手动/PAC 模式切换与服务停止后的恢复。
  - [x] **实现与自动化/无头回归（2026-12-06，`b8a6b52`）**：连接页新增「速率」列与详情抽屉单连接实时上下行速率，主机/速率/下载/上传/时长表头支持点击升降序排序并适配窄宽窗口布局；系统代理将 `AutoConfigURL` 纳入 Phase 1 四键日志、文件锁与外部冲突恢复控制器（兼容旧 v1 日志升级恢复），新增仅监听 `127.0.0.1` 的本地 PAC HTTP 服务（支持绕过列表自动生成与自定义模板占位符），切回手动模式、停止内核或 PAC 服务意外停止时均自动恢复原系统代理。`go vet ./...`、`viva vet`、全量 `go test -count=1 ./...` 及 `-tags vivahead` 深浅色检查通过。
  - [x] **Windows 沙箱实机验收（2026-12-06，Windows Sandbox `26100` + 官方 Mihomo `v1.19.34`）**：实测真实 WinINet 注册表在手动代理（`ProxyEnable=1`、`ProxyServer=127.0.0.1:7890`、无 `AutoConfigURL`）与 PAC 模式（`ProxyEnable=0`、`AutoConfigURL=http://127.0.0.1:<port>/proxy.pac?v=1`、HTTP 200 可达）间热切换，切回手动后旧 PAC 服务立即关闭；PAC 模式下停止内核实测 WinINet 恢复为 `ProxyEnable=0` 且 `AutoConfigURL` 清除、PAC 服务关闭，重启内核后 PAC 自动重新生效；连接页实测 3 条真实代理连接展示、表头排序（`速率 ↓` 等）与详情抽屉实时速率字段（沙箱内 PowerShell 回调流未产出非零下载字节，非零单连接速率与排序数值由单元测试覆盖）。

## Phase 4：桌面打磨、分平台发布与备份

### 4.1 Windows 桌面体验

- [x] 跟随系统深浅色（`ThemeSystem` + Viva `PageConfig.FollowSystemTheme`），可选 Windows 11 Mica / Acrylic（`Config.WindowBackdrop`），静默启动到托盘（`StartMinimized`）。
  - [x] **实现与自动化/无头回归（2026-12-06）**：默认主题调整为 `ThemeSystem`，接入 `PageConfig.FollowSystemTheme` 与 `app.WatchSystemAppearance` 实时同步系统深浅色；新增 Windows 11 `Mica` / `Acrylic` 窗口材质配置（`Config.WindowBackdrop` + `OnBackdropChange` 半透明底色与不支持时的纯色回退）、静默启动到托盘（`StartMinimized` / `--minimized`，仅托盘可用时隐藏主窗口）及简体中文 / English 双语切换（默认跟随系统语言）。`go vet ./...`、`go vet -tags vivadev ./...`、`viva vet`、全量 `go test -count=1 ./...` 及 `-tags vivahead` 深浅色/中英文布局检查均通过。
  - [x] **Windows 沙箱实机验收（2026-12-06，Windows Sandbox `26100`）**：原生窗口实测跟随系统浅色 → 深色 → 浅色实时切换（背景亮度 `245.9 → 17.7 → 245.9`）；实测切换 `Mica` / `Acrylic` / `关闭` 时真实 `DWMWA_SYSTEMBACKDROP_TYPE` 依次为 `2` / `3` / `1` 且截图可见半透明壁纸透色；开启「静默启动到托盘」重启后主窗口保持隐藏（`VivaNativeWindow vis=False`）驻留系统托盘，可通过全局热键立即唤起；中英文默认随系统 `zh-CN` 启动并支持手动即时切换。
- [x] 全局快捷键使用 Viva `app.RegisterGlobalShortcut`，支持代理开关、出站模式切换和唤起/隐藏窗口；能提示注册冲突。
  - [x] **实现与自动化/无头回归（2026-12-06）**：新增 `ShortcutManager` 基于 `app.RegisterGlobalShortcut` 管理「开关系统代理」「切换出站模式」「唤起/隐藏窗口」三组全局快捷键（支持推荐组合填入、格式校验、内部重复与系统占用冲突标记），`CycleOutboundMode` 与 `ToggleSysProxy` 均支持跨线程安全执行。单测与 `Driver.PressGlobalShortcut` 端到端测试均通过。
  - [x] **Windows 沙箱实机验收（2026-12-06，Windows Sandbox `26100`）**：外部进程先用 Win32 `RegisterHotKey` 占用 `Ctrl+Alt+M` 后，设置页准确标出红色「注册冲突」与系统报错并保留其余两组正常生效；释放占用重新保存后三组均显示已注册，窗口失焦状态下实测 `Ctrl+Alt+P` 开关系统代理、`Ctrl+Alt+M` 轮换出站模式（`rule → global`）、`Ctrl+Alt+S` 隐藏并重新唤起窗口全部生效。

### 4.2 正式打包与应用更新（与平台移植分开验收）

- [x] Windows：在便携测试包基础上完善 zip 与 NSIS，补齐 `viva package`、`makensis` 和 GitHub Actions 构建；在干净环境验证首次安装、覆盖升级保留用户数据、卸载后不残留系统代理。
  - [x] **实现与构建链路（2026-12-06）**：补齐 `assets/icon.png`（256×256）与 `viva.toml` `[windows]` 用户态安装配置；扩展 `cmd/prepare-geodata` 与 `scripts/package-windows.ps1` 支持 `zip,nsis` 出包、`makensis` / `NSIS_HOME` 探测、跨盘原子落盘、`viva feed` 签名清单与 `SHA256SUMS.txt`；补齐 `.github/workflows/ci.yml` 与 `.github/workflows/release.yml` 及 `docs/RELEASE.md`，并新增 `--recover-sysproxy` 独立代理恢复入口（GitHub Actions 云端运行待推送远端仓库后触发）。
  - [x] **Windows 沙箱实机验收（2026-12-06，Windows Sandbox `26100` + NSIS `v3.11`）**：实测 `shine-0.1.0-windows-amd64-setup.exe /S` 干净安装至 `%LOCALAPPDATA%\Programs\Shine`（注册表 `DisplayVersion=0.1.0`），启动并接入真实 Mihomo `v1.19.34` 开启系统代理（WinINet `ProxyEnable=1`）；经 `0.2.0` 覆盖升级后 `%APPDATA%\Shine` 用户文件与设置完整保留、注册表更新为 `0.2.0`；正常退出并执行 `Uninstall.exe /S` 后程序目录、卸载注册表项清空且 WinINet 无代理残留（`ProxyEnable=0`、无 `AutoConfigURL`）。
- [x] Shine 应用更新（区别于 Phase 3 的 Mihomo 更新）：GitHub Releases 存放产物，`viva/update` 检查 Ed25519 签名清单；明确清单生成和签名、应用内置公钥、CI 私钥管理、产物大小与 SHA-256，以及安装版和便携版各自的更新流程。先验证拒绝错误签名及坏包，再开放更新入口。
  - [x] **实现与自动化回归（2026-12-06）**：新增 `internal/appupdate` 与 `internal/state/app_update.go`，基于 `viva/update` 校验 Ed25519 签名清单（内置 `public_keys.txt` 支持多钥轮换、`feed_url.txt`、嵌入 `viva.toml` 版本与 AppID，CI 私钥仅走 `VIVA_UPDATE_KEY` Secret 并在出包前校验公私钥匹配）；按运行目录 `Uninstall.exe`/卸载注册表自动区分安装版（NSIS 静默升级）与便携版（带 zip-slip/符号链接/根可执行文件检查解包后走 `update.Install` 原子目录替换），并在设置页开放「应用更新」卡片（未配置公钥的开发构建默认禁用）。单测与 UI 回归覆盖缺签、错钥、篡改清单、过期清单、错 AppID、错 SHA-256、错大小、zip-slip 拒绝及安装/便携双流程，`go vet`、`viva vet`、`go test -count=1 ./...` 及 `-tags vivahead` 检查全绿。
  - [x] **Windows 沙箱实机验收（2026-12-06，Windows Sandbox `26100` + 本地可信 HTTPS 更新源）**：使用 `viva update-keygen` 与 `viva feed` 签发 `v0.2.0`（含 NSIS 与 ZIP 双产物及 24h 过期时间）；在真实运行窗口实测拒绝错误 Ed25519 签名与篡改末尾字节的坏包（UI 明确报错且 `updates/` 零残留）；放行真包后分别完成安装版 `0.1.0 → 0.2.0` 静默 NSIS 升级自动重启与便携版 `0.1.0 → 0.2.0` 原子替换自动重启（便携版升级不写入 NSIS 注册表或 `Uninstall.exe`）。

### 4.3 macOS 与 Linux 移植

- [ ] macOS：`networksetup` 系统代理、`LaunchAgent` 开机自启、Unix Socket IPC、`.app` / `.dmg`；验证系统代理恢复与安装，分发前落实签名与公证。
  - [x] **实现、交叉编译与自动化测试（2026-12-07）**：完成 `internal/sys/darwin_sysproxy.go`（`networksetup` 手动/PAC/Bypass、多服务日志与 `flock` 崩溃恢复、`ErrSysProxyChanged` 外部修改保护）、`internal/sys/darwin_autostart.go`（`~/Library/LaunchAgents/dev.shine.mihomo.plist`）、`internal/sys/platform_darwin.go`（`0700` 目录 Unix Socket IPC）、`main.go` AppKit `runtime.LockOSThread()` 与 `SIGINT`/`SIGTERM` 优雅退出；补齐 `viva.toml` `[mac]`、`scripts/package-macos.sh`、多平台 `.github/workflows/ci.yml` / `release.yml` 及 `docs/PLATFORMS.md`。`GOOS=darwin`（`amd64`/`arm64`）内部包交叉编译与单测全绿。
  - [ ] **macOS 真机验收（待 macOS 硬件/CI）**：需在真实 macOS 上验证 `.dmg` 安装、托盘与 GUI 渲染、`networksetup` 崩溃恢复与冲突、LaunchAgent 开机自启、真实 macOS Mihomo Unix Socket IPC，以及 Developer ID 签名公证（`spctl -a -vv`）。
- [ ] Linux：按 GNOME/KDE 和 X11/Wayland 列环境矩阵，按环境验证系统代理（`gsettings` / KDE / 环境变量的实际作用范围）、XDG Autostart、Unix Socket IPC 及发行包；快捷键按 Viva 实测支持范围标注，不以可编译视为完整适配。
  - [x] **实现、交叉出包与自动化测试（2026-12-07）**：完成 `internal/sys/linux_env.go`（GNOME/KDE/Other × X11/Wayland 探测）、`internal/sys/linux_sysproxy.go`（GNOME `gsettings` 与 KDE Plasma 5/6 `kreadconfig`/`kwriteconfig` + D-Bus KIO 通知，带日志崩溃恢复与外部修改保护，不支持桌面返回 `HTTP_PROXY` 引导）、`internal/sys/linux_autostart.go`（XDG Autostart `.desktop`）、`internal/sys/platform_linux.go`（`$XDG_RUNTIME_DIR/shine/mihomo.sock` `0700` IPC）、`viva.toml` `[linux]`、`scripts/package-linux.sh`（`tar.gz`/`deb`/可选 `rpm`）及 `docs/PLATFORMS.md` 环境矩阵；`GOOS=linux`（`amd64`/`arm64`）全量编译与 `viva package --target linux` 出包通过。
  - [x] **Ubuntu 24.04.4 LTS（WSL2 + WSLg）真机实测（2026-12-07）**：原生 Linux 内核运行 `internal/sys` 与 `internal/mihomo` 全量测试（`flock`、Unix Socket IPC、`SIGTERM`）；实测 GNOME `gsettings`（`dbus-run-session`）与 KDE `kreadconfig5`/`kwriteconfig5` 手动/PAC/冲突检测/崩溃恢复、Sway `HTTP_PROXY` 引导报错、XDG Autostart 读写删除；实测自动下载并校验 SHA-256 的 Linux Mihomo `v1.19.34` 经 `0700` Unix Socket 通信；实测 Wayland（`XDG_SESSION_TYPE=wayland`）全局快捷键返回 `app.ErrUnsupported`、X11（`DISPLAY=:0`）注册成功；实测 `.deb` 安装/卸载、`.tar.gz` 解包，在 WSLg 拉起真实 GPU 渲染窗口（验证 Viva `v0.6.12` 依赖 X11/XWayland 的 `DISPLAY`）与 `SIGTERM` 优雅退出零残留；实测 Linux `viva/update` 签名在线自更新（本地可信 HTTPS 源拒绝错签与篡改 `.tar.gz`、`.deb` 安装版拒绝原地覆盖报 `ErrManagedExternally`、便携 `.tar.gz` 完成 `0.1.0 → 0.2.0` 原子替换自动重启拉起新版真窗口且保留用户数据、自动清理 `.old`）。
  - [ ] **完整 GNOME Shell / KDE Plasma 6 桌面验收（待独立 Linux 桌面环境）**：需在完整桌面会话验证托盘图标与菜单、Chromium/Firefox 走系统代理与终端环境变量边界、X11 全局快捷键实机触发及 KDE `kwriteconfig6` 热加载。

### 4.4 备份与恢复

- [x] WebDAV 备份/恢复配置与订阅：明确纳入的文件和敏感字段；验证新安装恢复及错误备份不覆盖可用数据。
  - [x] **实现与自动化回归（2026-12-06）**：新增 `internal/webdav`（零新增外部依赖的 RFC 4918 WebDAV 客户端与自校验 ZIP 备份引擎）、`internal/state/webdav.go`、设置页「WebDAV 备份与恢复」卡片（带恢复确认弹窗）及说明文档 `docs/WEBDAV.md`。明确纳入 `manifest.json`（逐文件大小与 SHA-256）、`config.json`、`profiles/*.yaml` 与 `overrides/*.yaml`，排除 `cores/`、`work/`、`updates/` 与代理恢复日志；永不导出 `webdav.password`、`core.binary_path` 与 `auto_start`，恢复时保持 `sys_proxy.enabled` 与 `tun.enable` 为关闭；`core.secret` 与 `core.authentication` 默认脱敏并支持显式开关，远端地址强制 HTTPS（仅回环允许 HTTP）。恢复前在内存全量校验清单、SHA-256、路径穿越与 YAML 合法性，通过 `Store.ReplaceBackupState` 加锁原子落盘并在失败时自动回滚。`go vet`、`viva vet`、全量 `go test -count=1 ./...`（含 9 类坏包拒绝与新装恢复回归）及 `-tags vivahead` 检查全绿。
  - [x] **Windows 沙箱实机验收（2026-12-06，Windows Sandbox `26100` + 本地可信 HTTPS WebDAV + 官方 Mihomo `v1.19.34`）**：实例 A 在真窗口完成连接测试与备份上传，落盘 ZIP 核对仅含清单声明文件且未泄露 `core.secret`、`webdav.password` 或本机路径；新装实例 B 先恢复服务端预埋坏包被明确拒绝且本地 `KeepMeLocal` 订阅与浅色主题零改动，随后确认恢复正常备份后界面即时热切为深色翡翠绿主题、恢复 `OfficeSub` 订阅与 `DebugOv` 覆写、保留本机内核路径与 WebDAV 密码且系统代理/TUN 保持关闭，同时真实 Mihomo 自动热重载并在代理组页展示 `SG-01`（第三方外部 WebDAV 服务商未在本轮实测）。
