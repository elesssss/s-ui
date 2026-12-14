# S-UI v1.6.10 · L2TP/IPsec 接入版

基于 [alireza0/s-ui](https://github.com/alireza0/s-ui) v1.6.10 的本地扩展版本，保留原有 sing-box 面板、用户管理、路由和订阅功能，新增 **L2TP/IPsec 入站**。

L2TP/IPsec 与面板运行在同一个 s-ui 进程中，不依赖独立的 strongSwan、xl2tpd 或 pppd 服务。前端默认简体中文，已保存的语言选择仍然有效。

> 本版本不是原版官方发布。L2TP/IPsec 已完成代码接入和本地协议回归，但目标爱快固件的多拨兼容性仍需实机验收。最新前端修改已通过类型检查和构建；不能将较早版本的测试结果视为所有后续修改均已验证。

## 安装或升级到最新版本

### Linux/macOS

```sh
bash <(curl -Ls https://raw.githubusercontent.com/bryet/s-ui/main/install.sh)
```

## 文档导航

- [L2TP/IPsec 使用说明](doc/l2tp/usage.md)
- [接入及后续原版升级计划](doc/l2tp/integration-plan.md)
- [升级检查清单](doc/l2tp/upgrade-checklist.md)
- [实施与验收记录](doc/l2tp/implementation-status.md)
- [协议来源及本地修改](core/protocol/l2tp/UPSTREAM.md)
- [开发规范](CONTRIBUTING.md) · [安全说明](SECURITY.md) · [许可证](LICENSE)

原版面板/API 文档可参考 [上游 Wiki](https://github.com/alireza0/s-ui/wiki)，但其中不包含本版本新增的 L2TP/IPsec 功能，具体行为以本地源码和文档为准。

## 功能概览

| 功能 | 说明 |
| --- | --- |
| 多协议入站与出站 | 保留 Mixed、SOCKS、HTTP、VLESS、VMess、Trojan、Shadowsocks、Snell、AnyTLS、Hysteria、Hysteria2、TUIC 等；可选功能受构建标签限制 |
| L2TP/IPsec 入站 | IKEv1/PSK、NAT-T ESP、L2TP、PPP/MS-CHAPv2，每认证会话独立 IPv4 和 gVisor 栈 |
| 用户管理 | 用户绑定入站、凭据编辑、停用/删除/改密、流量限额、到期及手动断开 |
| 路由与 DNS | L2TP TCP/UDP/DNS 接入现有 sing-box 路由，按统一用户名匹配 `auth_user` |
| ICMP | 按路由与出站能力转发，不为无法到达的目标伪造成功回包 |
| 订阅 | 保留其他协议的链接、JSON 和 Clash 订阅；L2TP 不生成伪标准出站或 URI |
| 原生 VPN 连接信息 | 用户二维码弹窗的“链接”标签显示 L2TP/IPsec 连接说明二维码，点击可复制 |
| 前端 | 默认简体中文、多语言、主题切换；移除右上角支持按钮，用户操作栏保留原有编辑/删除/二维码/统计入口 |
| 健康与资源 | 监听异常检测、协议关闭回收、准入/队列限制及栈、TCP/UDP 流的资源预算 |

Naive/Cronet、Tailscale、Cloudflared、OpenConnect、OpenVPN 等可选能力需结合实际构建配置判断，不能仅凭表单或注册类型认定已包含。

## 平台与依赖

### L2TP/IPsec 服务端

- 实际支持 **Linux + `with_gvisor`**。
- 只承载 IPv4；不支持的平台或缺少构建标签时会明确报错。
- 同一设备或公网 IP 不存在“一条线”硬限制；多账号拨号、共享 SA 和 SA 切换有对应处理与本地测试，但仍需目标设备验收。
- 不创建服务端系统 TUN，不自动配置主机 IP 转发、NAT 或防火墙。

### 源码构建

当前 `go.mod` 使用 Go **1.27.4**、sing-box **1.14.7**，完整版本以 `go.mod` / `go.sum` 为准。需要：

- Go 1.27.4 或满足项目要求的更新版本。
- Node.js 26 与 npm，使用 `frontend/package-lock.json` 锁定依赖。
- C 编译器及目标平台 libc 开发文件：**SQLite 需要 CGO**。
- 跨架构构建时，需要对应的 CGO 交叉编译器和目标系统库。

不要用独立 l2tp-server 的 `CGO_ENABLED=0` 命令构建面板发布版本；Go 编译成功也不代表 SQLite 能正常工作。

## 构建

以下命令在项目根目录执行。构建不会启动面板或修改主机网络。

### 1. 编译前端

```sh
npm ci --prefix frontend
npm run build --prefix frontend
```

`build` 包含 `vue-tsc --noEmit` 和 Vite 打包。产物位于 `frontend/dist/`。

如果项目使用前端 Git 子模块，必须同时保留本版本的前端修改；直接更新到上游前端会丢失 L2TP 表单和相关交互。

### 2. 嵌入前端产物

后端通过 Go embed 读取 `web/html/`，只修改 Vue 源码不会更新二进制中的面板。

已有产物先移到临时目录，再复制最新产物，避免保留旧 JS/CSS：

```sh
if [ -d web/html ]; then
  old_frontend=$(mktemp -d)
  mv web/html "$old_frontend/html"
  printf '旧前端保存在：%s/html\n' "$old_frontend"
fi
mkdir -p web/html
cp -R frontend/dist/. web/html/
```

### 3. 本机精简构建

```sh
. ./build-tags.sh
TAGS=$(tags_for test)

CGO_ENABLED=1 GOWORK=off go build \
  -mod=readonly -trimpath \
  -tags "$TAGS" \
  -ldflags '-s -w -checklinkname=0' \
  -o bin/sui ./
```

此处的 `test` 是 **构建配置名称**，不会运行测试。它包含 L2TP 所需 gVisor 和其他基础标签，但不包含可选 Naive/Cronet 出站。

- `-s -w`：移除符号表与调试信息。
- `-trimpath`：移除构建路径信息。
- `-checklinkname=0`：与该配置中的 linkname 标签配套。

`build.sh` 使用 `dev` 配置并包含额外的 musl/Cronet 依赖。普通 Linux 构建建议使用上面的显式命令；完整 Naive/Cronet 发布需按对应工具链准备，不应直接删标签或忽略链接错误。

### 4. Linux amd64 交叉编译

在非 amd64 主机上先准备目标编译器。例如 Debian/Ubuntu 的 arm64 主机可安装：

```sh
sudo apt-get install gcc-x86-64-linux-gnu libc6-dev-amd64-cross
```

然后编译：

```sh
. ./build-tags.sh
TAGS=$(tags_for test)

CC=x86_64-linux-gnu-gcc CGO_ENABLED=1 \
GOOS=linux GOARCH=amd64 GOAMD64=v1 GOWORK=off \
go build -mod=readonly -trimpath \
  -tags "$TAGS" \
  -ldflags '-s -w -checklinkname=0' \
  -o bin/sui-linux-amd64-l2tp ./
```

当前本地产物 `bin/sui-linux-amd64-l2tp` 为动态链接 ELF，要求 **glibc ≥ 2.34**，不适用于原生 Alpine/musl 环境。重新构建时要求可能随工具链变化，发布前应核验：

```sh
sha256sum bin/sui-linux-amd64-l2tp
readelf -h bin/sui-linux-amd64-l2tp
readelf --version-info bin/sui-linux-amd64-l2tp
go version -m bin/sui-linux-amd64-l2tp
```

构建产物、前端依赖、打包目录、覆盖率及性能报告已纳入 `.gitignore`；源码、测试代码和文档应保留。

## 运行与部署

### 默认面板设置

| 项目 | 默认值 |
| --- | --- |
| 面板端口/路径 | `2095` / `/app/` |
| 订阅端口/路径 | `2096` / `/sub/` |
| 新数据库初始管理员 | `admin` / `admin` |
| 前端默认语言 | 简体中文；用户已有语言选择优先 |

**初始管理员凭据必须修改。** 首次部署应限制面板访问来源，配置 HTTPS 后再向外提供管理访问。

将与目标架构/libc 匹配的二进制放在运行目录，以该目录为工作目录启动：

```sh
./sui-linux-amd64-l2tp
```

不需要另启 `sing-box.service`，核心与协议服务在 s-ui 进程内。默认数据库目录为二进制所在目录下的 `db/`，也可通过 `SUI_DB_FOLDER` 指定。更新前备份数据库、凭据、证书和旧二进制。

仓库中的 `s-ui.service` 默认使用 `/usr/local/s-ui/sui`。手工安装时应使实际文件路径、服务工作目录和数据目录一致；先确认停服与备份，再替换产物。直接使用上游安装/升级脚本可能覆盖本版本并移除 L2TP 功能。

### 常用命令

```sh
./sui-linux-amd64-l2tp -v
./sui-linux-amd64-l2tp uri
./sui-linux-amd64-l2tp setting -show
./sui-linux-amd64-l2tp healthcheck
./sui-linux-amd64-l2tp backup -output backup.json
```

备份文件可能包含账号、PSK 和其他秘密，应按敏感凭据保管。命令行 `healthcheck` 检查面板监听；L2TP worker 健康由核心检查与面板看门狗处理，两者并不等同。

### 环境变量

| 变量 | 说明 |
| --- | --- |
| `SUI_LOG_LEVEL` | `debug` / `info` / `warn` / `error`，默认 `info` |
| `SUI_DEBUG` | 精确设置为 `true` 时启用调试模式，不建议生产使用 |
| `SUI_DB_FOLDER` | 数据库目录，默认二进制所在目录下的 `db/` |
| `SUI_UID` / `SUI_GID` | 容器 entrypoint 的降权运行选项，需同时核对文件权限和端口绑定能力 |

## L2TP/IPsec 配置

### 面板操作

1. **入站管理 → 添加 → L2TP/IPsec**。
2. 设置监听 IPv4、IKE 端口、公网 IPv4、PSK 和地址池。
3. 在用户管理创建或编辑客户端，绑定该入站，确认配置标签中的 `l2tp` 密码。
4. 打开该用户的二维码弹窗，在“链接”标签读取 L2TP/IPsec 原生连接信息。
5. 在爱快或操作系统原生 VPN 客户端中填写服务器地址、PSK、PPP 用户名和密码。

| 字段 | 规则 |
| --- | --- |
| 监听 IPv4 | 默认 `0.0.0.0`，不使用通用 TCP/IPv6 监听字段 |
| IKE 端口 | 默认 UDP/500，不能设为4500 |
| 服务器公网 IPv4 | 客户端实际到达的具体 IPv4，不是地址池网关 |
| PSK | 新建/缺失初始化和刷新均生成32位字母数字；输入框右侧刷新图标仅修改 PSK |
| 地址池 | 默认 `10.20.0.0/24`，规范私有 IPv4 /16～/29；首个可用地址作网关及客户端 DNS 地址 |
| PPP 用户名 | 跟随面板客户端统一名称 |
| PPP 密码 | 新建和“全部重置”与普通密码协议共用10位字母数字；单协议重置只改选定协议，已有自定义值保留 |

特殊协议的 UUID、Shadowsocks 密钥、Snell userkey 仍按其算法生成，不强行使用同一密码字符串。旧客户端缺少 L2TP 密码时，优先复用已有普通协议密码并持久化，不在每次导出时随机生成。

无启用用户时入站不监听；首个启用用户开始监听，最后用户移除后关闭监听。用户停用、删除或改密断开受影响 PPP 会话，其他用户保留；PSK、监听或池修改则重建该入站。

### 协议链与路由

```text
IKEv1 / PSK
  → UDP/4500 NAT-T ESP
  → L2TP
  → PPP / MS-CHAPv2
  → 每会话 gVisor
  → sing-box 路由、DNS 和 TCP/UDP 统计
```

每会话验证源 IPv4 等于分配地址。爱快为 LAN 设备转发时，需要在客户端侧按实际网络配置进行源地址转换；本服务不会自动为路由器的内网地址配置主机 NAT。

本地资源预算覆盖栈和 TCP/UDP 流，ICMP仍遵循相应流超时与出站能力。`memory_bytes` 是准入预留估算，不是 RSS 硬上限，生产应另配 cgroup/容器内存及文件描述符限制。

### 多拨与 SA 切换

实现支持独立 peer、多隧道/多 call 共用 SA，以及新 SA 接替旧 SA。跨 peer 的已有用户切换需要在新 carrier 上完成原 PPP 账号的随机 CHAP 证明；不能仅凭同一公网 IP、PSK或隧道编号接管会话。

旧 SA 删除有有界交接窗口。日志 `validating replacement carrier` 与 `replacement carrier verified` 可用于核对切换。目标固件需要支持相应 CHAP 处理；本地测试不代表所有爱快版本已兼容。

### 端口与权限

| 用途 | 开放要求 |
| --- | --- |
| IKE | 实际配置的 UDP 端口，默认500 |
| NAT-T ESP | UDP/4500 |
| L2TP | UDP/1701 仅在 IPsec 内，不对公网监听/开放 |
| 管理/订阅 | 按实际面板设置限制访问，不能仅放开 VPN 端口就忽略管理面安全 |

默认 UDP/500通常需要低端口绑定权限或 `CAP_NET_BIND_SERVICE`。本 L2TP服务端不需要 `CAP_NET_ADMIN`；若同时启用其他 TUN 功能，其权限需求另行判断。真实 ICMP socket 权限按系统配置确认。

## Docker

必须使用**从本版本源码构建的镜像**，不能认为上游 `alireza7/s-ui` 镜像已经包含本地扩展。

```sh
docker build -t sui-l2tp:local .
```

随后将 `docker-compose.yml` 中的 `image` 改为 `sui-l2tp:local`，再执行：

```sh
docker compose up -d
```

当前 bridge 示例映射面板2095、订阅2096、UDP/500和UDP/4500。自定义 IKE 端口需相应调整映射；不要映射公网 UDP/1701。数据库和证书使用持久化卷。

Dockerfile 使用独立的 Alpine/musl 构建环境和对应可选库。不要把当前 glibc amd64 二进制直接复制到 Alpine 镜像中。Docker构建与运行尚未作为本次实机验收完成。

## 测试与验收

```sh
. ./build-tags.sh
TAGS=$(tags_for test)

GOWORK=off go vet -mod=readonly -tags "$TAGS" ./...
GOWORK=off go test -mod=readonly -tags "$TAGS" \
  -ldflags '-checklinkname=0' \
  -skip '^TestSessionStackICMPRealPingPort$' ./...
GOWORK=off go test -mod=readonly -race -tags "$TAGS" \
  -ldflags '-checklinkname=0' \
  -skip '^TestSessionStackICMPRealPingPort$' ./core/protocol/l2tp/...

npm test --prefix frontend
npm run lint --prefix frontend
npm run build --prefix frontend
```

真实 ICMP 测试有权限/网络依赖，跳过时应明确记录，不能说“所有测试通过”。部分协议回归使用本地 UDP socket，但不启动实际生产 VPN 服务，也不修改主机路由。

当前验证状态：

- 接入阶段完整标签下 Go 测试、`go vet` 和 L2TP协议目录 `-race` 已通过。
- 最新前端及共享密码修改已完成类型检查、前端打包和Linux amd64精简构建。
- 最新修改新增的测试尚未重新执行；较早版本的前端测试结果不等同于最新版本结果。
- 尚未完成目标爱快双账号/多账号实机、旧SA删除、持续续期、实际权限及容器部署验收。

详细边界见[接入计划](doc/l2tp/integration-plan.md)及[实施记录](doc/l2tp/implementation-status.md)，如记录时间不同，以最新源码和实际验证输出为准。

## 代码位置与升级维护

| 目录/文件 | 职责 |
| --- | --- |
| `core/protocol/l2tp/` | 隔离的入站适配、设备、协议内部实现、数据面和回归测试 |
| `core/register.go`、`core/inbound_users.go` | 入站注册、用户热更新和协议会话断开 |
| `core/main.go`、`core/tracker_session.go` | 监听健康、路由统计与计数引用回收 |
| `service/l2tp.go`、`service/inbounds.go`、`service/client.go` | 凭据补齐/保存、用户注入与统一身份 |
| `frontend/src/components/protocols/L2tp.vue` | L2TP专用表单和PSK刷新图标 |
| `frontend/src/plugins/l2tpConnection.ts` | 原生连接信息生成，不生成伪代理订阅 |
| `frontend/src/types/clients.ts` | 默认共享密码、全部/单协议重置及旧凭据补齐 |
| `doc/l2tp/` | 接入计划、使用、升级与验收文档 |

每次原版升级应按[重接入计划](doc/l2tp/integration-plan.md)逐项合并，而不是覆盖整个 core 或直接降级依赖。保留协议来源清单、前端修改和用户数据备份；升级前重新检查 adapter/Scope、sing-tun/gVisor、用户热更新与订阅过滤接口。

## 安全与许可证

IKEv1/PSK 和 MS-CHAPv2 是兼容旧客户端的协议组合，不应视为现代 VPN安全设计的替代。保护共享PSK、PPP密码、数据库、备份、API token和二维码；用户离开或凭据泄漏时及时撤销并更新相关配置。

本版本保留上游 S-UI 的 GPL-3.0 [许可证](LICENSE)，并记录 L2TP代码来源。分发时保留第三方许可头并履行适用许可义务。上游安全联系与政策见 [SECURITY.md](SECURITY.md)；本地新增代码不能默认视为由上游维护或获得其支持承诺。
