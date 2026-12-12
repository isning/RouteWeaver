# RouteWeaver 功能对齐实施计划

固定版本、现有能力和逐项证据见[对齐验收表](PANEL-FEATURE-PARITY-2026-11-19.md)。截至 2026-11-23，对照表有 43 个范围内功能组：3 个标记支持、39 个部分支持、1 个缺少；另有 2 项明确范围外。排除 PostgreSQL、Fail2ban 和第三方面板迁移。

“部分”是功能组级汇总，可能表示该组仍有未实现、环境受限或明确拒绝的子项，不等于整个功能组均未实现；具体差异、固定版本及证据以对照表正文为准。

## 当前活动目标：路由、订阅与账户

本轮目标仅收口这三个模块。先完成路由表达与策略执行，再完成订阅发现、发布和客户端下载，最后完成账户授权、用量与周期行为。已经有明确拒绝证据的不可表达语义不算静默缺失；但必须在正常 UI 中给出目标核心和具体原因。外部设备身份、远端核心及生产数据不在本地验收范围内。

账户周期按授权生效日滚动。若授权开始时间早于周期锚点，锚点前不提供服务，授权在锚点时开始；这段时间不签发访问额度，也不补记用量。周期窗口必须把未来锚点作为下一状态边界，以便普通核心授权同步按时运行。历史账本不迁移，已结算用量不回算。

## 实施顺序与验收

逐模块闭环，不按功能名打勾。每个模块都按以下顺序交付：

1. **定范围**：从对照表列出具体差异、适用核心和固定版本，标出不支持项、环境限制及依赖；本模块不顺带扩展无关功能。
2. **做完整用户路径**：表单/API 输入、校验、保存、读取、编辑和失败反馈都可用；secret 按既有边界保存、脱敏和授权读取。
3. **做核心适配**：能力声明、渲染、导入/导出（适用时）一致；不支持的目标明确拒绝，不静默丢字段。
4. **验收运行行为**：配置变更涉及 Agent 时验证领取、应用和状态；有隔离本地环境时验证对应实际行为，例如握手、转发、撤销或恢复。没有可用外部端点/系统权限时，只记录具体缺失证据，不把它写成通过。
5. **收口记录**：在对照表写版本、命令、观察到的结果和未完成项；只有所有适用证据齐全才将模块标为完成。未完成的模块保留明确的下一项工作，不用总述代替。

### 模块顺序与可交付子项

先关闭已有模块中的执行缺口，再按独立子项推进协议，避免把多个协议合成一个无法验收的大任务。每个子项各自实现、验收和更新状态：

1. **核心与监听收尾**：补齐 Xray 共端口回落与子监听的身份关联、面向客户端的地址/端口/TLS 参数改写，以及旧版核心能力边界。普通 Xray 已有默认回落、SNI/ALPN/路径匹配、PROXY protocol、Unix socket、API 保存读取和原生转发证据。目标面板的功能是由一个 VLESS/Trojan TLS 入口分流到子入口；不把两个独立监听绑定到同一 IP、同一端口当作目标，因为它们争用同一个 socket，且固定版本面板文档描述的是回落分流，不是任意协议的独立 socket 复用。已有多监听 Agent 与流量结果复用，不重复跑；只为新增子监听关联和分享链接改写做定向验证。普通核心可由授权同步计划在额度账本达标后按周期撤下账号配置，但不提供实时流量限额；需要在线执行的流量/连接限制必须使用支持该能力的托管核心，静态凭据路径会拒绝带限制账号。
2. **协议差异**：依次处理 WARP、MTProto、MASQUE、XDRIVE；AmneziaWG 按用户决定暂不支持。每个协议先定核心支持方向与版本，再单独做表单/API、保存读取、渲染或明确拒绝、Agent 生命周期及适用流量/客户端导入。一个协议未完成不阻塞下一个可独立处理的协议，但不能把它们合并标记完成。
3. **现有协议和传输缺口**：先完成 OpenVPN 用户证书签发/分发/撤销闭环；随后按验收表拆分复用/Brutal、TLS/REALITY、安全参数、socket/嗅探等差异。XHTTP 与 FinalMask 已有本地 Agent 流量证据，除非其代码被后续改动影响，不重跑这些用例。
4. **路由、DNS 与订阅**：逐项完成负载均衡/故障转移、DNS 与规则资源、原生配置编辑和导入、剩余客户端格式及订阅交付差异。每种路由行为单独验证命中或切换，不能以配置可解析代替。
5. **连接器与系统能力**：完成 Tailscale、OpenConnect 的 Agent/真实请求或隧道验收。若当前机器缺少 TUN 权限或外部 Tailnet，保留为环境受限项；不触碰真实 VPS、不创建外部凭据。
6. **用户与用量**：处理动态上线/撤销、设备、批量操作和剩余客户端交付差异；验收从用户操作贯通到凭据、Agent 生效和实际账本结果。
7. **运维与核心服务**：先依据面板工作流界定各独立核心服务的范围，再完成范围内的部署/状态/失败处理；逐项完成备份恢复、通知渠道、版本/API 覆盖、国际化及 NTP/缓存缺口。
8. **总验收**：重新核对固定版本对照表和所有子项状态，再串行运行一次 `scripts/verify.sh full`。报告必须区分已验证、未实现、环境受限和明确不支持。

退出规则：外部端点、系统权限或受控客户端缺失时，记录缺少的具体运行证据并继续独立子项；不因此把模块标成完成。不得为让表格全绿而扩大产品范围或弱化验收标准。

成本控制：每个改动默认只跑一轮覆盖变更边界的最小定向检查，优先复用现有测试；同一行为不因字段/文案拆分而重复跑。API、UI、原生核心和 Agent 检查只在该改动触及相应边界时增加。只有新增或改变版本分支时才逐版本核验；只有数据面语义改变且有隔离夹具时才做原生流量验收。失败时先修复后只重跑失败用例；不因偶发资源问题扩大整套运行。完整 `scripts/verify.sh full` 在所有模块收口后串行运行一次。

| 模块 | 实现范围 | 模块验收 |
|---|---|---|
| 1. 核心与监听 | 一核心多监听，端口和网络绑定，跨服务器复制，回落，单监听变更，发布、启停、回滚 | 从表单和 API 提交，检查 Agent 只收到一个实例目标，原生核心处理每条监听的真实流量。验证同端口不同 IP、同核心回落、凭据隔离和回滚恢复 |
| 2. 现有协议 | VLESS、VMess、Trojan、Shadowsocks、SOCKS、HTTP、HY2、TUIC、Naive、ShadowTLS、Snell、Cloudflared、SSH；按核心补齐已有协议选项 | 对照固定版本可操作字段，验证编辑、保存、生成、启动及 TCP/UDP 行为；涉及用户凭据时验证独立签发和撤销 |
| 3. 传输与安全 | TCP Raw、WS、gRPC、HTTP Upgrade、mKCP、XHTTP、FinalMask、复用与 Brutal、Vision、现代加密、REALITY、TLS、socket 及嗅探 | 用原生配置检查和实际握手验证每类选项；验证错误证书、错误凭据及不支持的核心版本能明确失败 |
| 4. 路由、DNS 和订阅 | 出站链、负载均衡、故障转移、DNS/HTTP 客户端及规则资源、原生配置编辑和导入、订阅及客户端格式 | 实际验证规则命中、链路选择、主备切换、DNS、发布和客户端导入；轮换后旧订阅链接失效 |
| 5. 新协议与核心服务 | WireGuard、WARP、Tailscale、OpenConnect、OpenVPN、MTProto、MASQUE、XDRIVE、透明代理、Tor、Bridge、服务商出站及独立核心服务 | 每项通过 UI/API 保存及 Agent 生命周期验收，并按用途验证隧道、服务请求或数据流；适用时验证订阅交付。OpenVPN 必须按 sing-box endpoint 建模，分别核对客户端、服务端及路由/DNS 集成，不能只增加普通出站协议选项 |
| 6. 用户与用量 | 批量管理、监听授权、在线连接和设备、限额、到期、周期重置及计量 | 并发流量跨监听结算到同一账号；验证限额执行、到期和撤销，并用 UI/API 核对实际结果 |
| 7. 运维与面板 | 多服务器、核心复制和版本管理，实时日志、探针和连通性，备份恢复、通知、API 自动化、主题、安装、多语言、NTP 和缓存 | 验证实际部署、失败诊断、恢复与通知交付；验证备份可恢复，面板操作可通过各自正常入口完成 |
| 8. 总验收 | 逐项复核固定版本对照表与前七个模块 | 串行运行项目验证入口 `scripts/verify.sh full`。单独记录无法在当前环境执行的验收。所有必需行为均经验证后关闭目标 |

### 模块执行顺序

#### 2026-11-23 sing-box 服务器连接器拨号字段

普通 sing-box 连接器现支持 IPv4 与 IPv6 绑定地址、Protect socket 路径和 DNS resolver 的服务器、解析策略、超时、TTL、缓存开关及客户端子网字段。旧 `sourceAddress` 在编辑器中按地址族显示并迁移为新字段。领域与 renderer 校验限制其适用范围；Xray、链式拨号和协议专用 endpoint 会拒绝这些字段，DNS tag 只能引用当前核心系统 DNS。固定 sing-box 1.14.4 原生 `check` 接受生成配置。聚焦验收：`scripts/go.sh test -p=1 ./internal/render -run '^(TestServerConnectorSingBoxSharedDialOptions|TestNativeServerConnectorSingBoxSharedDialOptions|TestServerConnectorLocalBindReuseOptions|TestNativeServerConnectorMultipathTCP)$' -count=1`；`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestServerConnectorLocalBindOptionsPersistThroughAPI$' -count=1`；`pnpm --dir web exec vitest run src/server-connector-connection.dom.test.tsx -t 'address-family|migrates a saved sing-box source|local bind reuse options|network namespace' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`。Protect socket 实际回调、双地址族连接行为与 MPTCP 内核协商未验证。

## 路由、订阅与账户范围盘点（2026-11-23）

按验收表“路由、订阅与用户”段落逐行计数，共 10 个功能组：2 个标记支持、8 个标记部分支持。该数字是功能组计数，不是剩余代码任务数；“部分”混合了未核验、明确不支持和产品/环境边界。初步需要继续核对的事项：

| 功能组 | 当前记录 | 未收口事项 |
|---|---|---|
| 出站链和分流规则 | 部分 | 普通 sing-box 直接连接器已补齐 IPv4/IPv6 分别绑定、Protect socket 路径和可选系统 DNS resolver；单一旧 `sourceAddress` 编辑时会迁移到对应地址族。界面、API 往返、1.14.4 原生解析与类型检查通过。Protect socket 回调及双地址族连接仍缺目标主机运行证据。2026-11-23 本机 MPTCP 复核发现 `/proc/sys/net/mptcp/enabled=1` 且 `ip mptcp limits` 配置 `subflows 2`，但本机尝试给 TCP listener 设置 `TCP_ULP=mptcp` 返回 `EOPNOTSUPP`（errno 95），无法建立可观测的 MPTCP 对端，因此不计为运行验收；需换用支持 MPTCP ULP 的隔离测试主机后再验。Android/Apple 图形客户端专用网络策略不适用于 Linux Agent；完整面板配置迁移不属于本目标。 |
| 负载均衡和故障转移 | 部分 | 支持的健康组行为已有固定版本本机 Agent 数据面证据：sing-box 1.14.4 与 Xray 26.10.31 在首选探测失败后切换到其他成员；Xray 客户端健康组在 26.10.31 组内全失败时切换到固定备用出口，Xray 服务端在 26.10.31 组内全失败时通过 `fallbackTag` 切到组外备用出口。2026-11-23 复跑验收发现原生夹具仍把 SOCKS 凭据放在监听上，违反当前用户凭据归属规则；已改为按 principal 提供凭据后，四项定向原生用例通过：`ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray,sing-box ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/integration -run '^(TestNativeSingBoxHealthBalancerSwitchesWhenProbeFails|TestNativeXrayHealthBalancerSwitchesWhenProbeFails|TestNativeXrayHealthBalancerFallsBackWhenAllProbesFail|TestNativeXrayClientHealthGroupUsesFallbackWhenAllProbesFail)$' -count=1`。sing-box 不具备等价的固定组外备用出口，本平台保留明确拒绝；不伪造或近似渲染该语义。 |
| DNS、HTTP 客户端和规则资源 | 部分 | 已逐项检查固定对照表中的 hosts 映射、核心/客户端 DNS 规则、远程规则文件更新、文件版本固定/跟随、下载路由、HTTP/1.1–3、请求头、TLS/CA/pin/mTLS/ECH/uTLS 与固定核心校验和实流记录；当前未发现可在本机补齐的功能缺口。另复跑 sing-box 1.14.3 的本地 HTTP/3 规则文件下载实流：`ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/stock-cores/sing-box-1.14.3-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxDownloadsRemoteRuleSetUsingHTTP3$' -count=1` 通过。仅保留明确的核心边界（例如 Mihomo 不支持正则 DNS 选择、Xray 不支持 DNS 关键词选择器）并在保存/渲染时拒绝。未闭环的运行证据是 sing-box Apple 下载引擎实际运行、netns 真实隔离以及平台 Protect socket 回调设备验收；均已在对照表注明，不把 schema/check 结果当作实际网络行为。 |
| 原生核心配置导入与编辑 | 部分 | 来源导入仅抽取连接节点；完整控制面或第三方面板配置迁移明确排除。继续只核对订阅来源和受支持节点格式的导入/再导入保真。 |
| 用户凭据、限额、到期、重置周期 | 部分 | 托管 Xray 实时执行边界已有门禁证据；普通 Xray/sing-box 额度仍由账本同步后撤回，不是核心在线硬限额。 |
| 动态用户上下线、连接和设备政策 | 部分 | 设备名额只识别客户端主动提供的 HWID；没有可信硬件身份或对普通核心既有会话的即时断开。不得用 IP/并发连接替代设备身份。 |
| 批量用户管理 | 部分 | 继续对照批量方案、暂停/恢复、权限、失败回滚和周期边界的端到端证据，避免把管理 API 覆盖等同于全部界面行为。 |
| 订阅与二维码 | 支持 | 继续保留现有用户隔离和发布/轮换证据，不重复全量跑。 |
| 订阅格式、探测和展示 | 部分 | SIP002 Shadowsocks `obfs-local` HTTP 插件现可在导入、分享链接、sing-box 与 Mihomo 节点输出间往返；Xray 客户端目标明确拒绝该插件，避免丢字段。定向验收与 sing-box 1.14.4、当前 Mihomo 固定版本原生配置检查通过：`ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/stock-cores/sing-box-1.14.4-linux-amd64" ROUTEWEAVER_MIHOMO_BIN="$PWD/bin/cores/mihomo" scripts/go.sh test -p=1 ./internal/render -run '^(TestShadowsocksHTTPPluginShareLinkRoundTrips|TestShadowsocksHTTPPluginIsRenderedOrExplicitlyRejected|TestNativeShadowsocksHTTPPluginConfigurations)$' -count=1`；`git diff --check` 通过。继续逐项核实其他客户端映射、节点导入/再导入与目标核心路由投影；平台只保留用户要求的一个完整订阅 URL 模板，不扩展说明页模板系统。独立客户端应用导入尚未验收。 |
| 外部订阅与素材 | 支持 | 继续保留来源隔离、刷新/接受、快照与草稿跟进证据；来源变更不自动发布或应用。 |

这份盘点是矩阵范围定位，不宣称所有子项均已复核。出站拨号字段的表单、API、固定版本配置和主要限制已逐项核对；保护 socket 回调、双地址族流量、MPTCP 流量及真实 netns 隔离仍需目标主机运行证据。接下来继续核对订阅交付中尚未闭合的客户端/分享格式和节点重新导入，再逐项收口账户限制边界；对环境或核心确实不支持的行为记录明确证据，不把拒绝配置算作实现功能。

## 2026-11-23 托管 Xray Agent 账号验收

受管 Xray 原生门禁通过：`ROUTEWEAVER_CORE_BIN_DIR="$PWD/bin/cores" ROUTEWEAVER_XRAY_BIN="$PWD/bin/stock-cores/xray-26.10.31-linux-amd64" scripts/managed-runtime.sh`。Agent、Integration 与 HTTP API 三包的必需用例全部通过；覆盖 VMess 双账号应用/撤销、VLESS 多监听主体隔离、混合连接器链、Trojan 账号隔离、发布与复制、多用户持续服务、延迟心跳及 provider 暂停恢复。日志由门禁脚本写入 `bin/verification/managed-native.jsonl`。证据范围是本机回环原生进程，不代表生产主机部署。此次也修复了多主体路由再授权时错误复用另一个用户连接器凭据的问题，并调整相关旧测试夹具使账号凭据位于用户主体而非端点。尚未完成的是路由/订阅/账户矩阵逐项差距复核和最终 `scripts/verify.sh full`。

### 2026-11-23 出口替换中的逐用户中转凭据

出口替换现在支持把线路切换到普通 Xray 或 sing-box 的 VLESS/TCP 用户认证监听。预览和提交都会从当前入口用户与租户私有授权记录核对主体、线路、部署和凭据版本；为每个用户签发独立的新出口中转凭据，将新目标 principal、入口隔离连接器、授权的 `TransitCredentials` 和凭据占用记录，与部署草稿、线路及回执放入同一 CAS 事务。旧目标上的对应用户 principal 与旧隔离连接器从新草稿移除，原公开入口凭据保持不变。审查令牌对候选配置中的新生成密钥做副本脱敏，因此预览与提交重算仍能匹配；随机凭据只在最终事务中登记，冲突时整个草稿和授权更新一起失败。托管 Xray 作为目标仍明确拒绝，因为它没有此操作所需的普通 listener transit 契约；非 VLESS/TCP 目标仍按现有范围拒绝。

真实授权夹具下的出口替换 HTTP 回归覆盖并发幂等提交、收据重放、旧凭据移除、新目标账号凭据与租户授权一致、公开入口凭据不变，以及路线、监听或租户授权在预览后变化时拒绝旧审查并保留草稿。领域及全部出口替换定向测试通过：`scripts/go.sh test -p=1 ./internal/domain -run '^TestRetargetManagedExit' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestManagedRouteRetarget' -count=1`。新增 `TestNativePublishedManagedRouteRetargetPerUserTransit` 并纳入 `scripts/managed-runtime.sh` 必过集合；2026-11-23 本机原生 Agent/控制面集成门禁通过：`ROUTEWEAVER_CORE_BIN_DIR="$PWD/bin/cores" ROUTEWEAVER_XRAY_BIN="$PWD/bin/stock-cores/xray-26.10.31-linux-amd64" scripts/managed-runtime.sh`。该用例在 Agent 应用新旧部署后验证用户专属新中转凭据、公开入口凭据保持不变，并实际通过新出口完成回环流量；不代表生产节点部署验收。`git diff --check` 通过。托管 Xray 作为出口替换目标仍明确拒绝，因为它没有此操作所需的普通 listener transit 契约；非 VLESS/TCP 目标仍按现有范围拒绝。全量门禁尚未运行。

## 2026-11-23 原生配置导入范围复核

`internal/importer` 的 Xray、sing-box 与 Mihomo 完整配置入口属于订阅来源连接提取器：它把可表达的代理出站转换为来源节点，并对被省略的路由、DNS、分组和其他配置给出警告；`SourceSnapshot` 只保存连接端点，不承载整份客户端路由配置。因此不能把“路由未进入来源快照”当作一个安全的导入缺陷来修，往该路径塞入规则会越过现有领域边界。Xray 与 sing-box 的入口分别是 `parseXrayConfig`、`parseNative`，现有覆盖见 `internal/importer/import_test.go` 与 `internal/httpapi/xray_config_import_test.go`。本次未改代码、未重跑测试；后续路由工作应针对服务端/客户端规则领域和 renderer 的具体差异推进，而不是扩张来源导入语义。

| 阶段 | 模块 | 交付内容 | 退出验收 | 状态 |
|---|---|---|---|---|
| A | 内建订阅交付 | 订阅页提供用户自己的可复制/下载链接，正确应用平台 URL 模板；保留已选核心/客户端格式与用户隔离 | 已有 `/me/outputs/{id}/access` 生成链接、订阅页复制/下载入口，以及模板、账号隔离和 token 轮换的 HTTP/DOM 回归，见 `subscription_template_test.go`、`subscription_origin_test.go`、`task-experience.dom.test.tsx` 和 `Subscriptions.tsx` | 完成 |
| B | Tailscale endpoint | 完整 endpoint 表单、DNS/网络/路由参数、secret 脱敏、保存读取、sing-box 固定版本渲染 | UI 与 API 回归；固定版本原生 `check`；本地 Agent 可用时验收进程就绪和尾网请求，否则将 Agent/实流限制记为未验收 | 完成：endpoint 参数、通用拨号选项、渲染与定向检查已覆盖；真实 Tailnet 请求仍受外部凭据/网络条件限制，未计作已验收 |
| C | OpenConnect endpoint | 补齐与固定 sing-box schema 对应的参数、保存读取、secret 投影、渲染及 Agent 应用 | UI/API 与原生 `check`；本地 OpenConnect 服务端夹具进行认证及隧道流量验收；没有服务端时保留实流项未验收 | 完成：网络策略、首选/回退网络、回退等待时间、域名解析器与通用拨号选项已有定向 DOM、渲染和固定版本原生检查；系统隧道接口实际创建及 VPN 请求/隧道仍未验收 |
| D | OpenVPN 收尾 | 按用户签发、下载/导入、撤销的证书闭环；补齐对照表剩余字段 | API 验证账号隔离、证书及凭据不泄露，撤销后旧身份不能再连；固定版本原生检查并完成受控隧道请求 | 进行中：平台入口现在为每位 OpenVPN TLS 用户签发独立客户端证书；私钥仅保存在该用户授权记录并进入该用户的 sing-box 客户端配置或 `.ovpn` 下载。服务端部署只包含用户证书 SHA-256 指纹并要求证书校验；撤销/换证会从新部署身份中移除旧指纹，运行中的核心需重新应用后生效。证书签发隔离和指纹渲染定向用例通过。已在 sing-box 1.14.4 本机双进程 Agent 隧道中验证自签用户证书指纹校验、握手与 HTTP 转发；另有证书签发、私钥投影、`.ovpn` 用户证书嵌入和服务端指纹渲染定向用例。定向 Agent 验收已验证未登记证书被拒绝，移除用户主体并重新应用后旧证书无法再建立隧道。证书生命周期子项已完成；`.ovpn` 导入/导出现会保留 sing-box OpenVPN 端点的服务端 SHA-256 指纹、KU/EKU、证书配置档、TLS cipher/groups、tls-crypt-v2、pull-filter，以及 route-nopull、route-gateway/metric、redirect-gateway/private 和 block-ipv6。指纹以内联格式归一化，pull-filter 对参数引用并拒绝换行注入，静态密钥模式拒绝无法生效的 pull-filter。定向导入/渲染测试验证 sing-box JSON → `.ovpn` → OpenVPN 导入往返。OpenVPN 模块仍因对照表中的其他高级参数与导入/导出差异保持进行中 |
| E | 协议缺口 | WARP、MTProto、MASQUE、XDRIVE；AmneziaWG 按用户决定暂不支持 | 每项有 UI/API、能力拒绝、渲染/核心及适用的 Agent/流量证据；不得以协议名存在或解析通过关闭 | 进行中：MASQUE 已完成 Xray 26.10.31 的用户凭据签发、Xray 完整订阅交付及真实 Agent 隧道数据面验收；两个本地 Agent 分别应用服务端监听和发布的客户端配置，客户端 SOCKS 请求经 MASQUE 隧道抵达本机地址上的回显服务并返回原始载荷。历史版 Xray 仍拒绝 MASQUE。MTProto、XDRIVE、WARP 继续分项处理。MTProto 在当前固定 Xray 入站协议目录中不存在；对照版本的 3x-ui 通过独立 mtg sidecar 运行 FakeTLS，每个入站单独进程并单独加载客户端 secrets，不属于 Xray 核心或一核心多监听配置。若实现，需按 Agent 管理的独立服务建模，不能伪装成 Xray inbound；还需做二进制供应/版本校验、端口冲突、进程生命周期、凭据轮换和 Telegram 实流验收。AmneziaWG 从本轮范围排除，不再实现或计入验收 |
| F | 传输、安全与路由/DNS | 按对照表补齐 XHTTP、FinalMask、复用/Brutal、TLS/socket、REALITY 诊断、均衡/故障转移和 DNS/资源字段 | 每项注明版本/能力条件；原生配置与实际握手或规则行为分别验收 | 进行中：Xray 客户端策略组 `leastLoad` 已接入目标表单与订阅，并以 Burst Observatory 输出所需延迟偏差；Xray 26.10.31、26.3.27 真实进程流量均优先稳定线路。Mihomo 明确拒绝该策略，不做近似实现。域名关键字规则已贯通 UI、领域、资源导入及三个 renderer，Xray 26.10.31 和 sing-box 1.14.4 原生解析通过。锁定 Mihomo 1.19.32 已通过 `sticky-sessions` 配置解析及同来源/目标跨新连接的粘滞流量验收；Mihomo 1.19.32 客户端完整配置原生检查也已通过，该配置包含 `DOMAIN-KEYWORD` 规则。XHTTP 请求头、method、padding、post 大小/间隔与 noGRPCHeader 已贯通 UI、领域校验、Xray 渲染/导入；VMess v2 按 3x-ui 顶层字段格式导出并导入，VLESS/Trojan 使用 `extra` JSON 与 `x_padding_bytes` 往返。定向 Go 渲染/导入回归、Web 类型检查和单项 DOM 回归通过；Xray 26.10.31 原生配置检查通过。原生检查修正范围序列化格式并确认请求头只用于客户端，GET 只允许 Packet Up。已补 padding obfuscation、监听请求头上限、session ID/sequence/uplinkData placement、session 字符表/长度范围和 packet-up uplinkChunkSize；定向导入/分享链接往返、领域/渲染回归、库存 API 保存/读取、Web 类型检查及 XHTTP DOM 用例通过，Xray 26.10.31 原生配置检查覆盖四种模式及新增字段；原生检查发现并促成 header/cookie 上行位置限制为 packet-up。FinalMask 的 TCP/UDP mask、QUIC 参数、表单、保存模型、Xray 渲染/导入、VMess/VLESS/Trojan 分享链接往返和 secret 脱敏已完成；定向领域、往返、脱敏及 Xray 26.10.31 原生 `run -test` 通过。API 保存/读取验证 mask 配置保留、摘要密码脱敏和管理员 reveal；本地 Agent 应用 Xray 26.10.31 双侧 Fragment mask 后，VMess 至回显服务真实 TCP 往返通过（`TestNativeEndpointProtocolsLoopback/vmess/tcp/finalmask-fragment`）。Xray 26.10.31 VMess XHTTP auto、packet-up、stream-up、stream-one 四种模式均通过本机 Agent 双进程 TCP 回显；packet-up 另覆盖 padding obfuscation、session ID/query、sequence/header、POST 大小/间隔、noGRPCHeader、GET 和 uplink chunk |
| G | 用户与用量 | 动态上下线/设备策略、批量管理、剩余客户端格式与探测缺口（Happ 已接入） | 从用户操作走到订阅交付、Agent 应用、限额/撤销生效；账本结果匹配实际流量 | 进行中：用户会话列表、撤销其他/单条会话已有 API、账号安全 UI 与定向回归；用户授权在线状态以有效租约统计并在详情打开时每 15 秒刷新。设备绑定仍缺可信设备标识及核心执行契约，不能用 IP 或并发流替代。批量个人授权现覆盖方案分配、到期、停用、用量重置及在线 IP、并发连接和入口限速；组成员通过带预览/原子应用的用户组编辑批量维护，发布线路提供批量账号开通/撤销入口。HWID 只用于订阅配置获取名额，不等于核心设备绑定；可信设备绑定仍需要客户端与核心共同提供稳定设备身份，当前通用订阅/核心不能可靠实现。2026-11-22 计量方向：sing-box 原生、受管 Xray 准入和普通 Xray 用户统计的上传/下载计数贯穿 wire、账本和订阅头；旧汇总与无 epoch 的旧 Agent 数据仍明确为未知。定向发布绑定、HTTP 入账、Agent epoch、store、controlprotocol 与 Xray runtime 测试通过。普通 Xray/sing-box 不提供核心进程内逐字节实时限额；已审核部署启用自动授权同步后，会按账本撤回达到额度账号的发布凭据，并在周期重置后重新授权，均等待 Agent 应用 revision 后生效。Xray 26.10.31 与 sing-box 1.14.4 的 Agent 原生测试已覆盖达到额度、其他账号保持可用及周期重置后恢复。Xray 26.10.31 另增加按已应用主体采样的在线来源地址：私有 StatsService 每 5 秒限频读取，API 仅接受清单内主体及规范 IP，实例流量表显示地址和采样时间，并明确这不是设备身份。Agent 解析、HTTP 主体边界与 UI DOM 定向检查通过。Xray 26.10.31 本地 Agent 原生流量验收通过：已授权 VLESS 连接使用 127.0.0.2 来源地址，核心采集的地址经 Agent 上报并映射到管理员状态页；Xray 会忽略 127.0.0.1。sing-box 1.14.3/1.14.4 现按活动监听采集 Clash API 提供的连接来源 IP，并在核心流量表展示；其 API 不含认证主体，因此不归属用户。设备标识继续使用客户端显式 HWID，IP 不作为设备身份。|
| H | 运维与面板 | 统计、自动备份交付、通知渠道、版本/API 覆盖、国际化、NTP/缓存 | 逐项验证正常入口、失败状态和恢复；备份完成恢复验证 | 待开始 |
| I | 总验收 | 更新两份对齐文档并核对所有模块状态 | 全量门禁只运行一次且串行；报告已验证、未实现、环境受限及明确不支持 | 未开始 |

## 执行和记录

### 2026-11-20 进展

Xray fallback 现在可引用同一核心内的子监听 ID，库存编辑器提供同核心监听选择；API 校验引用存在、不能自指、服务器与核心一致且目标可接收 TCP，并拒绝 ID 引用和手填地址混用。部署渲染将该引用解析为子监听地址和端口；跨服务器复制会将默认与规则引用映射到副本监听 ID。订阅连接投影保留子监听的协议、传输与用户凭据，同时从其 TLS fallback 入口取得客户端 TLS/SNI/ALPN 参数，不复制服务端证书私钥。该子项的定向检查已覆盖表单交互、API 保存读取、渲染、复制和连接投影。

### 2026-11-21 路由、订阅与账户模块进展

服务端路由新增健康选择组，可供默认去向与规则去向引用。Xray 渲染为原生 `observatory`/`balancers`，并校验 prefix selector 不会误选组外连接器；sing-box 渲染为原生 `urltest`，显式备用出口因 schema 无法表达而拒绝。策略编辑器允许配置探测地址、周期、可选连接器，并按核心隐藏或拒绝不支持的选项。定向 Go 渲染测试、单项 DOM 测试、前端类型检查及 Xray 26.10.31 / sing-box 1.14.4 原生配置检查通过。两种核心现均通过本机 Agent 实流验收：探测端重置当前首选出口的 TLS 连接后，新建请求自动切换到另一出口。命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=sing-box scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeSingBoxHealthBalancerSwitchesWhenProbeFails$' -count=1` 与 `ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeXrayHealthBalancerSwitchesWhenProbeFails$' -count=1`。Xray 26.10.31 另通过 `TestNativeXrayHealthBalancerFallsBackWhenAllProbesFail`：两个组内出口探测失败后，真实请求经 `fallbackTag` 到达组外备用出口。Xray 的只读 RoutingService 和 sing-box 私有 Clash API 采集均已接入 Agent 与实例状态页，可见核心报告的组名、首选目标与采样时间；未完成首次检查或核心未报告选择时界面如实显示未知，不推断备用出口。sing-box 采集使用本机 Agent 启动固定版本核心并读取 `/proxies`，且拒绝不属于已发布组成员的目标。Agent、HTTP 上报边界、实例 API、DOM 和类型检查已有定向回归。本轮复验通过 `ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=sing-box scripts/go.sh test -p=1 ./internal/agent -run '^TestNativeSingBoxOwnedProcessStartsPrivateTrafficController$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestXrayBalancerObservationIsBoundedToAppliedConfig|TestSingBoxURLTestObservationIsBoundedToAppliedMembers)$' -count=1` 和 `pnpm --dir web exec vitest run src/instance-apply-feedback.dom.test.tsx -t 'no preferred selection|sing-box urltest selection' --maxWorkers=1`。sing-box 原生 schema 不支持固定备用出口，相关配置继续明确拒绝。

订阅链接、用户隔离、令牌轮换和常用 Mihomo/sing-box/Xray 交付已有矩阵中的既有 API、DOM 与原生证据，本轮未重复跑全套。Xray 完整客户端订阅新增自动优选（url-test/leastPing）与轮询负载组（load-balance/roundRobin），默认去向和规则去向均可引用；发布后下载的 HTTP 回归验证冻结产物保留 balancer 与探测配置。Xray 服务端也新增正向 AND/OR 路由编译，跨字段 AND 与有序 OR 展开为相邻规则，并以固定核心解析验证；目标 CIDR/GeoIP 的 NOT 已按 Xray 反向 IP 条件实现并通过真实 HTTP 代理流量验收；其他叶子取反、同字段交集和超过 128 条的展开仍明确拒绝。不同 Xray 自动组可共享节点；同组重复节点、前缀选择器会误选组外连接器的标签，以及 Xray 无法表示的延迟容差、fallback/leastLoad 和嵌套自动组明确拒绝。渲染、Xray 固定核心原生配置和发布下载回归通过：`scripts/go.sh test -p=1 ./internal/render -run '^TestXrayClient(ExportsHealthAndRoundRobinGroups|GroupsRejectUnrepresentableSemantics|HealthGroupsMayShareEndpoints)$' -count=1`、`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeXrayClientHealthGroupConfiguration$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestPublishedXraySubscriptionPreservesHealthTestGroup$' -count=1`。账户现有准入状态按有效租约/IP/流统计，不表示硬件设备；用户详情打开期间每 15 秒刷新。普通核心启用自动授权计划后，生效、到期、暂停和恢复会复用发布队列，等待 Agent 应用后生效；未启用计划时仍需手动发布。托管准入仅有明确受限的实时执行范围。设备绑定与跨核心即时断开仍是未完成项，需建立可信设备身份及核心执行路径，不能用连接数或 IP 冒充。

### 2026-11-22 路由 DNS 映射

核心实例现在可保存最多 128 条域名到 IP 地址映射，每个域名可指定 1 至 16 个 IPv4/IPv6 地址。库存编辑器按行编辑 `域名=IP[,IP]`，Xray 渲染至 `dns.hosts`，sing-box 渲染为 hosts DNS server，并将映射规则放在 FakeIP 匹配之前。服务端校验拒绝重复域名、非 IP 地址及无效输入。Xray 26.10.31/26.3.27 和 sing-box 1.14.3/1.14.4 原生配置检查、sing-box 两版本本地 DNS A/AAAA 实际应答、API 保存/读取与非法更新保留旧值、表单保存回归及前端类型检查通过。定向命令：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestCoreDNSHostMappingsPersistAndRejectInvalidUpdates$' -count=1`，`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^(TestServerDNSHostMappings|TestNativeServerDNSHostMappings|TestNativeSingBoxLocalDNSHostMappingAnswersIPv4AndIPv6)$' -count=1`，`pnpm --dir web exec vitest run src/server-dns-hosts.test.ts src/server-onboarding.dom.test.tsx -t 'DNS|domain mappings' --maxWorkers=1`，`pnpm --dir web exec tsc --noEmit --pretty false`。随后补齐普通 Xray 本机 DNS 服务端口：仅监听 127.0.0.1，由 Xray DNS 入站路由到内置 DNS 出站，复用核心上游和 hosts 映射；与 sing-box 一样在多监听配置中共享单个服务。Xray 26.10.31/26.3.27 的本地 Agent 均实际回答映射 A 查询，双监听配置断言只含一组 DNS 入站/出站；API 验证普通 Xray 保存端口并拒绝受管 Xray，表单保存回归及前端类型检查通过。定向命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_XRAY_BIN="$PWD/bin/stock-cores/xray-26.3.27-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^(TestNativeXrayLocalDNSHostMappingAnswersARecord|TestXrayMultiListenerSharesOneLocalDNSService|TestSingBoxDNSUpstreamCannotTargetItsOwnListener|TestNativeSingBoxLocalDNSHostMappingAnswersIPv4AndIPv6)$' -count=1`，`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestCoreLocalDNSPortPersistsForStockXrayAndRejectsManagedXray|TestCoreDNSHostMappingsPersistAndRejectInvalidUpdates)$' -count=1`，`pnpm --dir web exec vitest run src/server-onboarding.dom.test.tsx -t 'offers DoH and DoQ' --maxWorkers=1`，`pnpm --dir web exec tsc --noEmit --pretty false`。仅支持 loopback 本机服务；规则化 DNS 策略仍开放。远程规则资源现可在 profile 中选择固定当前已接纳版本或跟随最新版本；HTTP client 已支持协议版本和一组拨号选项，HTTP/2 与 HTTP/3 的本地下载行为现有固定版本证据；HTTP/3 用例只证明协商并完成资源获取，不代表每个 QUIC 参数均经线上抓包确认。

### 2026-11-21 核心与监听模块验收

核心与监听模块收口。默认/规则回落共享子监听稳定身份；部署渲染解析实际子监听地址与端口；订阅连接公布线路入口地址、端口及 TLS 参数，并保留子监听协议、传输和用户凭据。已有固定版本 Xray 原生回落流量、API/Agent 多监听发布及回退测试继续作为行为证据复用。普通 Xray 与 sing-box 停用账号会在部署配置中移除；普通核心不能在线执行的平台额度/连接限制不伪装成已生效，静态凭据签发会拒绝带运行时限制的账号。限制账号使用托管 Xray 在线执行能力；sing-box 的账本采样不等于实时准入执行。

本次最小定向回归通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestStockPublicationAuthorizationBoundaries$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestPublishedRoutePrincipalsRequireExactAppliedManifest$' -count=1`、`scripts/go.sh test -p=1 ./internal/domain -run '^TestPrincipalProjectionUsesTLSFallbackIngressForChildShareLink$' -count=1`。覆盖普通核心停用/到期撤下、带运行时限额的静态凭据拒绝及 fallback 订阅连接投影。第一次编译暴露了现有 `verifyServerInventory` 缺少成功返回及测试文件未使用的导入，已修复后通过。未运行全量门禁。

定向检查通过：`scripts/go.sh test -p=1 ./internal/render -run '^TestXrayFallbackResolvesSiblingListenerByStableID$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestEndpointFallbackInventoryRoundTrip|TestPublishedPrincipal|TestOutputAttribution|TestCopyDeploymentInventoryRemapsFallbackListenerReferences)' -count=1`、`scripts/go.sh test -p=1 ./internal/domain -run '^TestPrincipalProjectionUsesTLSFallbackIngressForChildShareLink$' -count=1`、`pnpm --dir web exec vitest run src/connection-fields.dom.test.tsx -t 'selects a same-core child listener' --maxWorkers=1`、`pnpm --dir web typecheck`、`git diff --check`。未运行全量门禁。

### 2026-11-21 普通核心授权自动同步

普通 Xray 与 sing-box 的已审核部署现在保存授权投影、下一次开始/到期/套餐周期边界和已排队 revision。控制面每分钟检查该部署关联账号的有效授权；发生暂停、重新启用或授权状态变化时，只有原部署草稿未变且上一 revision 已由 Agent 确认，才通过原发布事务排队新的核心配置。周期边界会触发授权/计量窗口复核；若账号凭据投影未改变，只更新下一周期边界，不制造无意义的核心 revision。检查和发布共用 schedule CAS，防止并发的手动拒绝被过时自动任务覆盖。部署详情显示等待应用、自动同步、需重新检查或提交失败状态。定向授权投影、操作幂等键、schedule 并发令牌与草稿变化 API 检查通过；单个详情 DOM 回归及前端类型检查通过。本机 sing-box 1.14.4 与 Xray 26.10.31 均端到端通过真实 Agent 应用、用户暂停/恢复、到期及未来生效边界 API、自动新修订和真实 VLESS 请求：暂停/到期后仅目标用户被拒绝，恢复后原凭据重新可用，另一用户继续通行；同两项原生验收还覆盖固定日周期边界登记、边界到期后续排下一周期，以及验证上一周期的 73 字节记录留在账本中但不计入新周期。命令分别为 `ROUTEWEAVER_CORE_BIN_DIR="$PWD/bin/cores" ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=sing-box scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativePublishedStockSingBoxAutomaticAuthorizationSync$' -count=1` 与 `ROUTEWEAVER_CORE_BIN_DIR="$PWD/bin/cores" ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativePublishedStockXrayAutomaticAuthorizationSync$' -count=1`。周期边界计量也通过存储层定向验收：日历周期与手动重置均按精确观测边界拆分，缺少边界证据的跨周期区间不会被猜测拆分（`scripts/go.sh test -p=1 ./internal/store -run '^TestCounterCalendarAndManualBoundaryNeedExactObservation$' -count=1`）。订阅交付的设备名额仅依据客户端自报的 X-HWID，不等同可信设备绑定或核心并发限额；后两者仍未实现，不能以 IP 或连接数代替。普通核心在线用量限额仍不具备实时执行能力。

每个模块先从对照表列出尚缺的用户操作及涉及的核心版本，再实现正常入口。验证覆盖适用的 UI、API、Agent、核心及订阅链路。原生解析、进程运行和实际转发各有独立证据。修复后运行聚焦回归，将版本、可复现命令、结果及剩余限制补入验收表。模块中还有必要行为缺失或待验收时保留开放状态。

日常改动先运行离用户操作最近的一项定向回归，默认跑一轮。优先复用现有用例，只有现有断言覆盖不到新增行为时才补测试。仅修改文案或排版时按改动检查页面，涉及导入识别时运行对应的导入用例。涉及交付或运行行为时，再加一项能直接验证该行为的 HTTP 或原生用例。仅在失败、偶发问题或环境异常需要确认时重跑。每个小补丁最多选择覆盖该行为所需的定向检查，不重复跑已通过且未受影响的套件；全量检查仅用于阶段 I。

固定版本矩阵集中在核心兼容性变动或首次模块验收时运行，复用仍适用的已通过结果。模块交付时合并运行受影响的检查，全量门禁留到总验收并串行执行。验收表记录实际运行的检查及仍缺的证据。

### 2026-11-22 账户周期边界授权身份切换

普通核心授权自动同步补齐周期滚动：周期边界后，活动账号的核心 principal 使用新周期 ID，授权投影指纹随之变化，既有调度器据此通过标准发布事务生成新 revision 并等待 Agent 确认。Xray 26.10.31 与 sing-box 1.14.4 均以真实 Agent 和 VLESS 请求验收：边界前后 principal cycle ID 不同，新 revision 被应用，下一边界继续排期；先前周期的账本记录仍保留且不会计入新周期。定向检查通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestAuthorizationProjectionAdvancesMeterCycleAtBoundary|TestAuthorizationProjectionTracksAccountChanges|TestStockPublicationAuthorizationBoundaries)$' -count=1`，以及此前分别记录的 `TestNativePublishedStockXrayAutomaticAuthorizationSync` 和 `TestNativePublishedStockSingBoxAutomaticAuthorizationSync` 原生命令。未运行全量门禁。可信设备身份绑定、核心侧设备数量限制和普通核心实时用量限额仍未实现；订阅交付的 X-HWID 名额限制属于配置交付控制。周期 ID 更新只代表周期归属切换，不代表核心能实时执行流量额度。

产品规则已确认并写入有效策略：若周期锚点晚于授权开始时间，所有额度类型在锚点前均为 `not-started`；旧状态中已签发的准入预算仍先结算已上报用量，然后拒绝续发。锚点时开始服务。周期窗口将未来锚点报告为下一边界，包括不自动重置周期，供授权同步调度器及时执行。定向测试通过：`scripts/go.sh test -p=1 ./internal/service ./internal/store -run 'TestEntitlementDoesNotServeBeforeItsCycleAnchor|TestFutureAnchor' -count=1`，`scripts/go.sh test -p=1 ./internal/service -run '^TestCycleWindowSchedulesFutureAnchorForEveryMode$' -count=1`，`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestFutureCycleAnchorControlsStockPublicationBoundary|TestStockPublicationAuthorizationBoundaries)$' -count=1`。不迁移或回算历史账本。

### 2026-11-22 远程规则文件下载连接

客户端配置的远程规则文件新增可选下载连接，支持直连（默认）、节点或策略组。领域校验要求引用存在且不可选择拒绝动作；Mihomo 渲染为规则提供方的 `proxy`，sing-box 渲染为远程 rule-set `http_client.detour`。同一字段不适用于服务端规则资源，服务端校验明确拒绝，避免静默忽略。定向领域/渲染测试、草稿 API 保存/重读与无效引用诊断、规则编辑器 DOM 回归和前端类型检查通过，Mihomo 1.19.32 与 sing-box 1.14.4 原生配置检查通过；未执行真实规则文件下载流量。命令：`scripts/go.sh test -p=1 ./internal/domain ./internal/render -run '^(TestRemoteRuleResourceDownloadRouteMustReferenceAUsableAction|TestRemoteRuleResourcesDownloadThroughSelectedRoute)$' -count=1`、`pnpm --dir web exec vitest run src/profile-runtime-numeric.dom.test.tsx -t 'proxy route used to download' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。

### 2026-11-22 分流配置中的规则文件版本策略

分流编辑器为已引用的本地规则文件增加版本策略选择，可固定当前已接纳版本或跟随最新已接纳版本。切换只修改当前草稿；跟随策略在选择时绑定资源库最新已接纳版本，仍由保存动作提交。`pnpm --dir web exec vitest run src/routing-task.dom.test.tsx -t 'accepted file pin|routing profile follow the latest accepted' --maxWorkers=1` 验证旧固定版本切换为跟随后引用最新版本、规则条件不变且保存前没有写入；`pnpm --dir web exec tsc --noEmit --pretty false` 与 `git diff --check` 通过。远程文件下载仍受其资源更新策略控制，不提供不可兑现的本地固定摘要。

### 2026-11-22 远程规则下载 HTTP client

sing-box 规则文件下载可选择自动协商、HTTP/1.1、HTTP/2 或 HTTP/3，并配置版本回退、网卡/IP 绑定、路由标记、连接超时、TCP Fast Open、keepalive、HTTP/2 流控和 HTTP/3 QUIC 包参数；其余已建模拨号项包含本地地址端口策略、地址重用、Multipath TCP、UDP 分片、网络选择/回退、域名解析器和连接池时限。设置作为 profile 私有值保存；共享资源清单拒绝携带该设置，Mihomo 渲染明确拒绝 sing-box 专属选项。领域验证、profile API 保存读取、sing-box/Mihomo 定向 renderer、界面回归、TypeScript 检查与 sing-box 1.14.4 原生配置检查通过。新增 loopback 行为测试实际运行 sing-box 1.14.4：本机 HTTPS/HTTP2 fixture 收到 HTTP/2 规则文件请求；本机 QUIC/HTTP3 fixture 收到 HTTP/3 请求。两项都使用临时测试 CA、直连路由及空规则文件，不依赖公网。测试还曾捕获 `detour` 指向空 `DIRECT` 出站会令 sing-box 启动失败，渲染现对直连省略 `detour`，原生下载回归随之通过。sing-box 官方拨号说明将 `network_strategy`、`network_type`、`fallback_network_type` 和 `fallback_delay` 限定为启用了自动接口检测的 Android/Apple 图形客户端；生成配置现会在选用这些字段时启用 `route.auto_detect_interface`，界面同时标明平台限制。该测试验证配置前置条件和字段保留，不代表已完成 Android/Apple 设备上的网络切换实测。[官方拨号字段说明](https://sing-box.sagernet.org/configuration/shared/dial/)

定向命令：`ROUTEWEAVER_MIHOMO_BIN="$PWD/bin/cores/mihomo" ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/cores/sing-box" scripts/go.sh test -p=1 ./internal/domain ./internal/render ./internal/httpapi -run '^(TestRemoteRuleResourceHTTPClientOptionsAreProfileScopedAndValidated|TestRemoteRuleResourcesDownloadThroughSelectedRoute|TestMihomoRejectsSingBoxRuleDownloadHTTPOptions|TestNativeRemoteRuleResourceDownloadRoute|TestNativeSingBoxDownloadsRemoteRuleSetUsingHTTP2|TestNativeSingBoxDownloadsRemoteRuleSetUsingHTTP3|TestRemoteRuleResourceDownloadRoutePersistsAndRejectsMissingReferences)$' -count=1`。新字段的固定 sing-box 1.14.4 schema 解析命令：`ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/cores/sing-box" ROUTEWEAVER_SINGBOX_1_14_4_BIN="$PWD/bin/stock-cores/sing-box-1.14.4-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxRemoteHTTPClientIsolationOptionsOn144$' -count=1`。UI 选择与类型回归：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestRemoteRuleResourceDownloadRoutePersistsAndRejectsMissingReferences$' -count=1`、`pnpm --dir web exec vitest run src/profile-runtime-numeric.dom.test.tsx -t 'sets the proxy route used to download a remote rule file' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。同轮补齐 sing-box HTTP client 的 `netns` 与 `protect_path`：两项按 profile 私有字段保存，拒绝控制字符和超长输入，分别生成原生 `netns`/`protect_path`；UI 仅在下载连接设置中显示，并说明目标系统/客户端要求。配置检查验证 1.14.4 接受字段，但没有声称验证实际命名空间或平台保护回调。自定义请求头现按 profile 的远程规则文件独立配置，支持一个字段的多个值；复用传输头安全校验，拒绝保留/冲突字段名和 CRLF 注入。Renderer 输出 sing-box 原生头字段。领域、Renderer、profile API 保存/读取与 UI 定向回归通过，sing-box 1.14.4 真实 HTTP/2 下载夹具确认 `Authorization` 和多值 `X-Rule-Channel` 确实发送。TLS 覆盖仍未建模，作为本模块剩余差异继续核对。

### 2026-11-22 HTTP 代理订阅分享链接

URI 订阅导入与客户端分享链接现支持 `http://` 和 `https://` HTTP 代理。HTTPS 使用可选 `sni` 查询参数保留 TLS 服务器名；用户名、密码、IPv6 地址和节点名称均经 URI 编码后往返。未建模的路径、查询参数及 TLS 选项仍拒绝导入/导出，分享链接仍采用整组无损策略。定向渲染/导入回归：`scripts/go.sh test -p=1 ./internal/importer -count=1` 与 `scripts/go.sh test -p=1 ./internal/render -run '^(TestHTTPShareLinksPreserveAuthenticationAndOptionalTLS|TestClientShareLinksRefuseLossyOptionsAcrossEntireList|TestModernShareLinksPreserveAuthenticationAndTLS)$' -count=1`。本项不代表其他尚未实现的客户端协议格式已经支持。

### 2026-11-22 客户端 DNS 域名规则

完整配置运行设置新增精确域名、域名后缀和有界域名正则到 DNS 解析器的规则，领域校验拒绝无效域名、重复同类规则和缺失解析器；规则按精确匹配优先、后缀最长优先、正则最后渲染。正则使用共享 RE2 校验并由 UI 编辑；Xray 输出 `regexp:`，sing-box 输出 DNS 与 route resolve 的 `domain_regex`，Mihomo 明确拒绝该规则。sing-box 输出 DNS route action，并为出站目标生成 route resolve 动作以触发该 DNS 选择；Mihomo 输出 nameserver-policy；Xray 为域名规则生成专属 DNS server 并保留默认解析器作为未匹配回退。Mihomo 自定义 DNS TLS SNI 当前明确拒绝，避免丢弃该字段。定向 Go 领域/三种 renderer 与 sing-box 固定版 schema 测试、运行设置 DOM 保存回归（15 项）、前端 TypeScript 检查，以及真实 profile 保存、发布、下载后由 Mihomo 1.19.32、sing-box 1.14.3、Xray 26.10.31 各自启动并把域名请求路由到第二个本地 DNS 的 HTTP 实流验收通过。用两个 DNS 返回不同回环地址，观察到只有被选上游可达测试源站。新增 `TestNativePublishedClientDNSDomainRule` 的正则子用例，真实发布并下载客户端配置后，sing-box 1.14.3/1.14.4、Xray 26.10.31 与历史固定版 Xray 26.3.27 均将 `resolved.example.invalid.` 请求送到配置的第二 DNS 并到达隔离 HTTP 源站；领域/renderer、运行设置正则 DOM 与 TypeScript 检查通过。Mihomo 对此规则显式拒绝。历史版定向命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_CLIENT_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativePublishedClientDNSDomainRule/xray-historical-regex$' -count=1`、`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_CLIENT_PROCESS_TESTS=sing-box scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativePublishedClientDNSDomainRule/sing-box-historical-regex$' -count=1`。三核心已有用例已纳入 native-cores 选择门禁。该项不代表 DNS/路由矩阵或整个模块验收完成。

### 本轮服务端分流与 DNS 增量验收

服务端分流新增域名关键字条件，已完成编辑器输入校验、Xray 与 sing-box 原生渲染，并拒绝 Xray 无法精确表达的关键字 AND/NOT 组合。DOM、定向 Go 渲染、Xray 26.10.31 与 sing-box 1.14.4 原生配置检查及前端类型检查通过。明细见 `PANEL-FEATURE-PARITY-2026-11-19.md` 的“服务端域名关键字分流”。此项不代表路由、订阅与账户模块整体完成。

2026-11-22：客户端 DNS 规则新增精确域名固定 A/AAAA 答案。UI、领域校验、Xray `dns.hosts` 与 sing-box hosts server/route 渲染、profile 保存读取及发布下载均已定向验证；空地址、无效/重复 IP、非精确域名和解析器冲突会被拒绝。证据与命令见对照表“DNS、HTTP 客户端和规则资源”。sing-box 1.14.4 与 Xray 26.10.31 已通过真实订阅配置的固定地址解析和 HTTP 到达验收；Mihomo 1.19.32 现将固定答案渲染到顶层 `hosts`；原生发布订阅流量验收通过并确认没有查询默认 DNS。不能据此标记整个 DNS 或路由模块完成。


2026-11-22：分流条件新增有界域名正则（最多 512 字符，使用 Go RE2 语法并禁止逗号/换行分隔符）。Mihomo classical 与 sing-box rule-set 导入也保留该条件。服务端 Xray 与 sing-box、客户端 Mihomo 与 sing-box 各自输出原生正则匹配；Xray 客户端在原生字段规则中输出 `regexp:`，支持正则单条件、正则 OR，以及正则与不同字段条件的 AND；同一域名字段内正则交集和正则取反明确拒绝，避免有序域名区域编译静默近似。服务端 Xray 对 regex 的 AND/NOT 仍由同字段交集/取反保护逻辑拒绝，精确相同表达式可按现有同字段逻辑保留。领域、导入、渲染及编辑器定向用例通过；固定 Mihomo 1.19.32、sing-box 1.14.3 客户端配置检查，Xray 26.10.31 与 sing-box 1.14.3 服务端配置检查通过；Xray 26.10.31 和 sing-box 1.14.4 的 HTTPS 代理实际流量均按 `^localhost$` 拒绝匹配域名；Xray 26.10.31 客户端正则线路另通过 `TestNativeXrayFullClientRoutesDomainRegexTraffic` 实测命中拒绝并保留后续后缀代理路由。命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_MIHOMO_BIN="$PWD/bin/cores/mihomo" ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/cores/sing-box" scripts/go.sh test -p=1 ./internal/domain ./internal/render -run '^(TestDomainRegexMatchValidationIsBoundedAndCompiled|TestClientDomainRegexRoutingIsRenderedOnlyWhereRepresentable|TestNativeServerDomainRegexConfiguration|TestNativeClientDomainRegexConfiguration)$' -count=1`、`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestServerDomainRegexRejectsMatchingHTTPSProxyTraffic$' -count=1`、`scripts/go.sh test -p=1 ./internal/resources -run '^(TestMihomoClassicalRuleMatch|TestSingBoxSourceRuleMatch)$' -count=1`、`pnpm --dir web exec vitest run src/server-condition-editor.dom.test.tsx -t 'domain regex' --maxWorkers=1` 和 `pnpm --dir web exec tsc --noEmit --pretty false`。这些是域名条件子项证据，不代表模块验收完成。

Xray 核心实例新增 DoH/DoQ 上游设置，Xray 26.10.31 与 26.3.27 的 DoH 实流转发、DoH/DoQ 原生解析、API 保存重读/预检、表单回归与类型检查均通过。SNI 覆盖明确拒绝，证书需覆盖 IP。loopback 本机 DNS 服务已由该上游解析链支持并单独验收；DNS 规则仍开放。详见对齐证据中的“Xray 服务端加密 DNS”及“路由 DNS 映射”。

### 2026-11-22 Xray GeoIP/GeoSite 分类选择

Xray 分流编辑器现在可浏览配置中的 geodata 分类，不要求用户记忆代码。授权管理员目录 API 读取控制面当前配置的 Xray `geoip.dat` 与 `geosite.dat`，列出 GeoIP/GeoSite 代码及 GeoSite 属性；浏览器可以选择 `!code` 排除项和 `code@attribute`。校验接受真实官方目录中的 `BYTEDANCE-AI-!CN` 一类代码，同时拒绝只有标点的类别。缺少资源、查询失败或已保存代码不在当前清单时，不会清空或重写已有值。目录解析限定输入大小、分类数量和属性数量，并拒绝格式错误的 protobuf。OpenAPI 已声明管理员读取权限和响应字段。定向 HTTP/API 测试使用合成 geodata 验证格式错误/超量拒绝与授权读取；另从固定 Xray 26.10.31 官方归档读取实际 GeoIP/GeoSite 文件，通过管理员目录 API 验证真实类别 `private`、`google` 及非空完整目录。DOM 使用合成目录验证选择、GeoIP 排除与 GeoSite 属性，整个分流编辑器 DOM 文件 15 项通过。定向命令：`ROUTEWEAVER_XRAY_ARCHIVE="$PWD/bin/stock-cores/xray-26.10.31-linux-amd64.download" scripts/go.sh test -p=1 ./internal/httpapi -run '^TestAdminCanBrowseStockXrayArchiveGeoData$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestXrayGeoCatalogReadsGeoIPAndGeoSiteCodes|TestXrayGeoCatalogRejectsMalformedAndOversizedCategories|TestAdminCanBrowseConfiguredXrayGeoDataCatalog)$' -count=1`、`pnpm --dir web exec vitest run src/server-condition-editor.dom.test.tsx --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`、`git diff --check`。这里只验证控制面目录读取与解析，不作为 Xray 数据面行为验收。依据 Xray `GeoIPList`/`GeoSiteList` protobuf 结构及域名属性字段：[官方 schema](https://github.com/XTLS/Xray-core/blob/main/common/geodata/geodat.proto)。

## 剩余工作队列

按模块顺序逐项推进。每个条目只有在正常 UI/API 操作、保存与读取、目标核心验证及适用的 Agent/客户端行为均有证据后，才从待办移到验收表的“支持”；尚无实现的条目先完成最小可用工作流，不把单纯 schema 可解析算作完成。

| 顺序 | 工作项 | 当前状态 | 完成条件 |
|---|---|---|---|
| 1 | 核心与监听收尾：Xray 回落子监听关联、客户端分享地址改写，以及普通核心限额/停用差异 | 完成 | 回落子监听身份、API 持久化、渲染、跨服务器复制、订阅地址/TLS 改写均已覆盖；固定版 Xray 原生回落和 Agent 多监听行为已有验收。普通核心停用账号随配置撤下；授权同步计划可在额度账本达标后按周期撤下普通 Xray/sing-box 账号，提额后若已用量低于新额度可提前恢复，周期重置也会恢复。静态凭据仍不具备实时额度/连接限制；在线执行限制需使用支持该能力的托管核心。 |
| 2 | 协议余项：WARP、MTProto、MASQUE、XDRIVE；AmneziaWG 暂不支持 | 待开始 | 每个协议分别记录核心/方向支持；可用项贯通建模、UI、校验、渲染、Agent 与对应流量或客户端验证；不可用项明确拒绝 |
| 3 | Tailscale 与 OpenConnect 一等工作流 | 进行中 | OpenConnect 已有 sing-box 连接器领域模型、HTTPS 地址及凭据校验、常用及高级参数表单、连接器路由和 secret summary redaction；定向 DOM、API redaction、renderer 与 stock sing-box check 通过。已补充认证字段、移动客户端身份、Fortinet/TNCC 设备检查、UDP NAT/队列、重连、系统隧道、网络选择及 DNS 解析器。Tailscale 和 OpenConnect 专用表单现都包含通用拨号设置，覆盖 Fast Open、Keepalive、连接超时、来源地址、UDP 分片和 Multipath TCP。定向 DOM、API 持久化、renderer、sing-box 1.14.3/1.14.4 原生 check 与类型检查通过；领域校验拒绝网络选择策略与 Fast Open/绑定参数的冲突。Agent 在切换核心前检查系统接口所需的 TUN 设备与 CAP_NET_ADMIN，两个 endpoint 共用此检查。仍需在具备权限的环境验证系统接口创建，以及真实 VPN/Tailnet 请求或隧道行为。最终条件：在适用核心上提供完整配置入口、保存读取、渲染与 Agent 应用；凭据按用户/连接器边界管理；用真实请求或隧道验证 |
| 4 | OpenVPN 收尾 | 进行中 | `.ovpn` 下载已覆盖当前可无损表达的 TLS/静态密钥材料；服务端现可配置客户端证书校验模式、CA/指纹、名称匹配、TLS 版本/套件/曲线、证书用途约束、证书配置档案及控制信道保护（含 tls-crypt-v2 cookie）。保留无法由平台安全托管的证书/CRL 文件路径为非 UI 字段。API 持久化、表单保存、领域校验和 sing-box 1.14.4 原生配置检查通过。sing-box 1.14.4 静态密钥客户端/服务端已通过本机 Agent 双进程启动、监听就绪及经 SOCKS 到服务端隧道地址的 HTTP 请求验收。用服务端隧道地址触发 endpoint 本地转发，避免把测试流量误投到主机回环。真实 mTLS HTTP 隧道现已通过 sing-box 1.14.4 本机 Agent 验收；平台用户证书签发、分发及控制面撤销链路已实现并有定向测试。用户证书指纹模式的自签证书握手也已通过本机 Agent 验收。定向本机 Agent 验收 `TestNativeOpenVPNUserspaceAgentActivation` 已验证两名用户分别使用各自证书和密码完成隧道、未登记证书被拒绝，以及撤销一名用户并重新应用后旧证书被拒绝且另一用户仍可转发；该用例不证明已登记用户之间的证书与密码一一绑定。 |
| 5 | 独立核心服务与其余服务实体 | 待开始 | DERP、resolved、SSM API、OCM、CCM、API、OOM 等逐项确认是否属于面板工作流；范围内项具备配置、部署、状态和失败呈现，范围外项写明依据 |
| 6 | 传输、安全、路由/DNS 的剩余字段 | 进行中 | 依据对照表逐项补齐 XHTTP、FinalMask、复用/Brutal、TLS/socket、REALITY 诊断及 DNS/资源缺口；选项必须有明确核心能力门槛。2026-11-21 已增加服务端健康选择组、核心能力约束、编辑入口和固定版原生配置检查；sing-box 1.14.4 Agent 实流已验证探测失败后的出口切换。Xray 26.10.31 Agent 实流已验证全员探测失败后使用组外备用出口；sing-box schema 不支持该选项并明确拒绝。Xray 核心 `RoutingService` 与 sing-box 1.14.3/1.14.4 私有 Clash API 的首选出口均已贯通 Agent 状态、HTTP 接口和实例页；目标成员边界校验、未知选择状态、DOM 与类型检查已有证据。服务端 DNS 映射与 Xray DoH/DoQ 上游已有单独验收；Xray GeoIP/GeoSite 条件现在可从实际配置 geodata 浏览代码和属性，定向 API、DOM 与类型检查通过，Xray 26.10.31 已从固定官方归档加载实际 GeoIP/GeoSite 数据文件，并通过含 `geosite:google` 与 `geoip:private` 的渲染配置原生检查。通用 DNS 服务/接管及其余路由、DNS 与资源差异继续按对齐表逐项收口 |
| 7 | 用户、订阅和交付剩余能力 | 进行中：平台核心流程已审查；外部 GUI 客户端与核心边界保留未验收/不支持 | 已有用户专属凭据、订阅访问/轮换、批量授权与撤销、准入租约和多种客户端交付。普通 Xray/sing-box 的已审核授权计划每分钟检测账户/授权变化并复用正常发布队列，等待 Agent 确认后继续；两种固定版本均已有暂停、恢复、未来到期和未来生效时间的 Agent 自动同步实流验收。新增普通 Xray/sing-box 的周期额度同步：已入账用量达到额度后锁存移除账号配置，周期重置后恢复；该行为是采样后配置撤销，不是实时限流。账本未知或读取失败时不会按零处理。定向回归覆盖额度达到、周期内锁存及重置恢复。订阅设备数限制只识别主动提交 `X-HWID` 的客户端，不代表硬件识别或已下载配置的实时管控。Xray 26.10.31 MASQUE 用户凭据及节点 JSON 导入/导出已贯通并有账号隔离回归；另有 IPv4/TCP Agent 隧道实流验证，其他协议版本和数据面边界仍开放。周期账本已按精确观测边界拆分；授权开始早于周期锚点时，锚点前不提供服务、不消耗额度，到锚点开始服务并启用该周期额度；历史账本不回写。缺少边界证据时不会猜测。2026-11-23 复核补充了未来锚点、订阅设备名额并发登记和批量重置幂等的聚焦验收；普通核心在线硬限额与可信硬件身份为明确能力边界，独立 GUI 客户端实际导入仍未验收。 |
| 8 | 运维和面板剩余能力 | 待开始 | 补统计、备份自动交付、通知渠道、版本管理、API 覆盖、国际化及常规/NTP/缓存；逐项验证成功、失败和恢复 |
| 9 | 总验收 | 未开始 | 复核固定版本对照表，串行执行一次 `scripts/verify.sh full`；区分已验证、未实现、受环境限制及不支持，不用跳过或编译成功代替行为验收 |

### 2026-11-23 Xray 服务端 GeoIP 实流

新增 Linux 本机核心测试 `TestNativeXrayServerGeoIPRuleRoutesPrivateAddress` 与 `TestNativeXrayServerGeoSiteRuleRoutesGoogleDomain`。Xray 26.10.31 加载固定官方 geodata：`geoip:private` 在默认拒绝下匹配本机私网地址并执行 direct；同一 GeoIP 实流也通过 Xray 26.3.27 验收，该旧版本测试不附加其无法执行的目标地址策略。`geosite:google` 与用户主体条件组合后，将 `www.google.com` 请求按规则改写到本地回显服务，证明命中 GeoSite 规则而不访问公网。定向命令 `ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeXrayServerGeo(IP|Site)RuleRoutes' -count=1 -v` 通过。范围仅覆盖固定核心版本、`private`/`google` 类别及本地 IPv4，不外推到其他类别或公网路由。另修复 sing-box 服务端规则将未支持的 GeoIP/GeoSite 和 HTTP header 条件落入通用 IP 网段匹配分支的静默误译；渲染校验现明确拒绝这些语义，GeoIP/GeoSite 错误指向 sing-box rule-set 资源。三个条件的 fail-closed 渲染回归通过，UI 已将 GeoIP/GeoSite 选择标记为仅支持 Xray。

### 2026-11-23 账户批量授权 API 复核

批量设置基础额度、启用状态、用量重置、到期时间、方案分配和在线 IP/并发/入口限速的 HTTP 回归通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestBatchUser(BaseQuota|EnabledStatus|UsageResetCanRetryWithoutErasingNewUsage|ExpiryPreservesExistingAuthorization|ServiceAssignment|LimitOverrides)$' -count=1`。当前用户管理界面的批量编辑与失败恢复回归也通过：`pnpm --dir web exec vitest run src/users-inventory-read-recovery.dom.test.tsx --maxWorkers=1`（17 tests）。覆盖分配方案、精确基础额度与冲突保留草稿、设置/继承个人限制、切换为停用时保留所选用户、相同操作号重试用量重置，以及明确清除批量到期时间。批量用户管理的普通 UI/API 路径现有聚焦证据；这不关闭整个账户模块，托管核心协议范围、普通核心按计划撤销的边界、可信设备身份及客户端交付差异仍按矩阵分别验收。

范围约束：PostgreSQL、Fail2ban 和第三方面板配置迁移已排除。不得为追求对齐而新增未经授权的外部账号/密钥、公开服务或真实服务器变更。

### 2026-11-21 订阅设备限制

订阅输出可配置最多 64 台设备；管理端可查看已登记设备并移除单台或清空记录。设备身份由客户端 `X-HWID` 提供，服务端只存租户/订阅作用域的哈希，不回显原始标识。限制应用于完整订阅、替代链接格式和配置包的内容交付；HEAD 探测不占名额。设备心跳单独保存，不改变发布访问修订。它不能识别未发送标识的真实设备，不能阻止已下载配置继续运行，也不替代核心在线连接管理。

定向验收通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionDeviceLimit' -count=1`、`pnpm --dir web exec vitest run src/output-access-boundary.dom.test.tsx --maxWorkers=1`、`pnpm --dir web run typecheck`、`git diff --check`。覆盖并发注册、跨交付入口限制、租户隔离、设备移除释放名额、HEAD 不登记、元数据隐私及访问修订稳定。模块仍标记进行中；普通核心用户准入的应用后撤销和更多客户端交付兼容仍待完成。

### 2026-11-22 设备名额重复请求

订阅设备指纹此前被 JSON 持久化层排除，导致已登记设备下次拉取时无法匹配，设备名额为 1 时连原设备也会被拒绝。现在哈希指纹随私有设备记录持久化，用户管理接口通过独立视图排除该字段；有效限制标头在每次受限 GET 上一致返回。迁移时会在有 HWID 的请求到来后移除旧格式中无法验证的空指纹记录，并为该请求重新登记设备。定向 HTTP 回归覆盖重复设备请求继续成功、旧记录名额释放、限制标头稳定、管理列表不泄露指纹和并发登记不超过额度。验收命令：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionDeviceLimit(CoversFeedVariantsAndCanBeManaged|SerializesConcurrentRegistration)$' -count=1`、`pnpm --dir web exec vitest run src/output-access-boundary.dom.test.tsx --maxWorkers=1`。

### 2026-11-22 Xray 客户端 leastLoad 策略设置

Xray 客户端稳定性优选现在可编辑 `expected`、最大 RTT、探测失败率容限、RTT 基线和按标签/正则匹配的线路权重。模型以毫秒保存时长，领域校验限制值域与正则；Mihomo 和 sing-box 对这些 Xray 专属设置明确拒绝，避免切换目标后静默丢失。UI 仅在 Xray `load-balance/least-load` 中显示这些字段。

定向领域和 renderer 检查通过：`scripts/go.sh test -p=1 ./internal/domain ./internal/render -run '^(TestXrayLeastLoadSettingsAreBoundedAndStrategyScoped|TestXrayClientExportsHealthAndRoundRobinGroups|TestXrayClientGroupsRejectUnrepresentableSemantics|TestMihomoRejectsXrayLeastLoadStrategy|TestNonXrayTargetsRejectXrayLeastLoadSettings)$' -count=1`。DOM 与类型检查通过：`pnpm --dir web exec vitest run src/group-membership.dom.test.tsx -t 'Xray least-load' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。Xray 26.10.31 和 26.3.27 原生 `run -test` 均接受完整策略配置：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_XRAY_BIN="$PWD/bin/stock-cores/xray-26.3.27-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeXrayClientHealthGroupConfiguration$' -count=1`。该用例验证配置解析，不声称对 RTT/权重参数单独做了运行时选择验证。

### 2026-11-21 Xray 服务端同字段分流条件

Xray 服务端布尔路由现在可合并同字段域名、端口和 CIDR 条件。精确域名和其父后缀取交集后保留精确域名；来源/目标端口列表与范围按区间求交，来源 CIDR 按地址集合求交；目标 CIDR 交集只在一侧集合包含另一侧时收窄，避免改变 Xray 在多 DNS 答案下的匹配行为。不重叠的域名分支会被消去。未知 GeoSite 类别交集及不能证明等价的 CIDR 集合仍报错，不猜测语义。

定向检查通过：`scripts/go.sh test -p=1 ./internal/render -run '^(TestXrayServer(ExpandsBooleanRouteRules|RejectsUnprovenBooleanRouteSemantics|IntersectsSameFieldConditions)|TestXrayInverseCIDRRouteRulesApplyToLiveTraffic)$' -count=1`。固定 Xray 26.10.31 原生配置与 HTTPS 代理流量验证通过：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^(TestXrayServerIntersectsSameFieldConditions|TestXraySameField(Port|CIDR|SourceCIDR)IntersectionAppliesToLiveTraffic)$' -count=1`。矩阵与 renderer 能力说明已同步；本轮未运行完整门禁。

### 2026-11-22 Xray 客户端 GeoIP/GeoSite 路由

完整客户端规则编辑器新增 Xray GeoIP 与 GeoSite 分类条件，提供类别示例并对其他目标明确禁用。客户端 renderer 将类别保留为 Xray 原生选择器；当 GeoSite 与不同类别或其他匹配器相交、或 GeoIP 与 CIDR 交集无法证明等价时拒绝渲染，不静默近似。固定 Xray 26.10.31 使用其归档内官方 `geoip.dat`/`geosite.dat`，运行 RouteWeaver 渲染的客户端 SOCKS 配置：GeoSite 命中和 GeoIP 私网命中被路由规则阻断，公网目标通过本地中继并完成回显。该数据面证据限定在固定版本、本地 SOCKS 路径。

定向检查：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_XRAY_ARCHIVE="$PWD/bin/stock-cores/xray-26.10.31-linux-amd64.download" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/render -run '^(TestXrayFullConfigRendersGeoIPAndGeoSiteRoutingRules|TestXrayFullConfigRejectsUnprovenGeoDataIntersections|TestNativeXrayFullClientGeositeRuleUsesOfficialData|TestNativeXrayServerLoadsOfficialGeoData)$' -count=1 -v`、`ROUTEWEAVER_WEB_TEST_WORKERS=1 pnpm --dir web exec vitest run src/profile-intent.dom.test.tsx -t 'GeoIP|GeoSite' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false` 与 `git diff --check`。完整门禁未运行。

随后复核 GeoSite 取反：Xray 文档的域名匹配器定义了 GeoSite 正向选择，反向选择语义只记录在 IP 字段，未提供 GeoSite 反向表达。因此 UI 在 Xray GeoSite 条件上禁用“不匹配”，并对已有负向数据提示明确限制；其他目标与 GeoIP 的取反选项不变。DOM 用例确认限制文案及禁用项，类型检查通过。依据：[Xray 官方路由规则](https://xtls.github.io/en/config/routing)。

### 2026-11-22 NekoBox 分享链接偏好

NekoBox Android 与 PC 以 `(Prefer share links Format)` 请求时，若冻结发布物包含节点分享链接，服务端返回原样逐行链接并加入 `Vary: User-Agent`；完整配置产物不含链接时保持主格式。显式管理员匹配规则优先级不变。定向验收：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionTemplateDeliveryAndRevocation$' -count=1`。NekoBox 官方说明列出 share links、Clash.Meta、v2rayN 与 sing-box outbound 订阅格式：[官方仓库说明](https://github.com/MatsuriDayo/NekoBoxForAndroid/blob/main/README.md)。该测试验证订阅 HTTP 协商，不代表实际 Android/PC 客户端 UI 导入验收。

### 2026-11-22 Xray 服务端 leastLoad 健康组

Xray 服务端健康检查组现可选 `leastPing`（默认）或 `leastLoad`。LeastLoad 设置复用受校验的 Xray 模型，支持期望线路数、最大 RTT、失败率、延迟波动基线和按稳定连接器 ID 设置权重；Renderer 为该策略输出 Xray 原生 `leastLoad` 及仅覆盖组成员的 `burstObservatory`，其他组仍使用普通探测。sing-box 对 Xray 专属字段明确拒绝。Xray 26.10.31 与 26.3.27 均通过固定二进制配置检查，定向 DOM 回归覆盖策略、线路数、RTT、基线、权重的草稿保存，前端类型检查通过。Xray 26.10.31 已通过本机 Agent 数据面验收：稳定 HTTP 代理与抖动代理均被探测，配置 leastLoad 权重后经 SOCKS 入站连续四次请求均走稳定代理，抖动线路未承载业务流量（`TestNativeXrayServerLeastLoadPrefersStableProbe`）。这证明服务端的策略、探测、设置和真实请求选择闭环；未声称覆盖远程节点或其他核心版本。

定向检查：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_XRAY_BIN="$PWD/bin/stock-cores/xray-26.3.27-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^(TestNativeXrayServerLeastLoadBalancerConfiguration|TestServerHealthBalancerRendersForFixedCores|TestServerBalancerRejectsUnrepresentableFallbackAndPrefixSelection)$' -count=1`、`pnpm --dir web exec vitest run src/server-policy-editor.dom.test.tsx -t 'Xray leastLoad' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。官方字段与策略语义：[Xray 路由和平衡器配置](https://github.com/XTLS/Xray-docs-next/blob/main/docs/en/config/routing.md)。

### 2026-11-22 NaiveProxy 分享链接往返

NaiveProxy 已有 sing-box 客户端配置，但此前分享链接无法表达该节点。本次补齐 `naive+https://` 与 `naive+quic://` URI：保留认证、名称和额外请求头；URI 不支持的自定义 SNI、ECH、TLS 变体及 Naive 并发/窗口调优会拒绝生成，避免丢字段。导入器同步识别这两种 URI 并恢复可表达字段。定向往返验收：`scripts/go.sh test -p=1 ./internal/render -run '^(TestModernShareLinksPreserveAuthenticationAndTLS|TestNaiveShareLinksRefuseUnrepresentableOptions)$' -count=1`。额外的 HTTP 交付回归将 Naive HTTP/2 与 HTTP/3 链接加入真实用户订阅发布：访问链接返回正确 scheme、认证、extra-headers/QUIC 选择；下载后重新导入保留这些字段，轮换令牌后旧地址失效。用例为 `TestOutputShareLinksFreezeReviewedNodesAndRespectRotation/naive-http2` 与 `/naive-quic`。这证明控制面订阅链路，不代表独立 NaiveProxy GUI 已实测；当前环境没有专用客户端可执行文件。Naive URI 约定参考 [NaiveProxy URI 规范](https://github.com/klzgrad/naiveproxy/issues/86) 与 [sing-box Naive 出站字段](https://sing-box.sagernet.org/configuration/outbound/naive/)。

### 2026-11-21 sing-box urltest 状态展示

sing-box 1.14.3/1.14.4 的 Agent 现从本地私有 Clash API 读取 `/proxies`，仅采集已配置 urltest 组的核心当前选择，并在实例状态页显示已发布的分组/连接器名称。API 校验上报的组、目标成员及部署身份；urltest 尚未完成首次探测时保留空选择并在 UI 显示未知。该状态表示核心当前首选目标，不表示组内所有连接器的健康度。sing-box 的固定备用出口仍明确拒绝。

本轮定向检查通过：

- `scripts/go.sh test -p=1 ./internal/controlprotocol ./internal/render ./internal/agent ./internal/httpapi -run 'TestSingBoxBalancer|TestSingBoxURLTestObservationIsBoundedToAppliedMembers|TestXrayBalancerObservationIsBoundedToAppliedConfig|TestSingBoxCoreTrafficIntentIsOnePrivateAgentRequestPerCore' -count=1`
- `ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=sing-box scripts/go.sh test -p=1 ./internal/agent -run '^TestNativeSingBoxOwnedProcessStartsPrivateTrafficController$' -count=1`（sing-box 1.14.3、1.14.4）
- `pnpm --dir web exec vitest run src/instance-apply-feedback.dom.test.tsx --maxWorkers=1`（26 项）及 `pnpm --dir web exec tsc --noEmit`
- `git diff --check`

完整验收门禁留到所有模块闭环后运行。

### 2026-11-21 Xray 路由条件取反

服务器分流对 `NOT network`（TCP/UDP）及 `NOT ip-version`（IPv4/IPv6）使用各自的精确补集映射。其他未证明等价的叶子取反仍拒绝，未改变既有布尔展开上限。

定向检查通过：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestXrayServer(InvertsNetworkAndIPVersionConditions|IntersectsSameFieldConditions|RejectsUnprovenBooleanRouteSemantics)$' -count=1` 和 `ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestXrayInverseCIDRRouteRulesApplyToLiveTraffic$' -count=1`。固定 Xray 原生解析通过；26.10.31 HTTPS 代理实际转发验证六种正反条件场景均通过。

### 2026-11-21 MASQUE 账户与订阅链路

Xray 26.10.31 MASQUE 监听现在可通过已发布线路签发逐用户用户名/密码；此前发布凭据 API 的 Xray 协议白名单漏掉 MASQUE，导致监听虽可渲染却无法给账号发放凭据。本轮补齐该版本门槛，并增加 API 回归覆盖 Alice/Bob 凭据隔离、本人 Xray 订阅包含本人账号且不含另一账号口令。连接表单回归也覆盖 Authority、路径、隧道 DNS、请求头和 ALPN；修复 MASQUE 请求头草稿在归一化时被跳过的问题。新增固定 Xray 26.10.31 的 Agent 实流回归：服务端监听与发布的客户端配置分别经本地 Agent 应用，再由客户端 SOCKS 发起 TCP 流量，经 MASQUE 隧道到达本机已分配地址上的回显服务并验证完整载荷往返。该项只覆盖 Xray 固定版本、IPv4、TCP 与本机回显路径，不代表跨平台或 UDP/MASQUE 全场景验收。

定向验收通过：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/httpapi -run '^TestPublishedXrayMASQUEUsesIndependentPasswordsAndSubscription$' -count=1`、`pnpm --dir web exec vitest run src/connection-transport-current.dom.test.tsx -t 'MASQUE connection settings' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`、Xray 26.10.31 listener/outbound parser tests，以及 `ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeXrayMASQUEPublicationPathLoopback$' -count=1`。完整门禁未运行。

## 当前模块

模块 1 已验证普通 Xray 26.10.31 和 sing-box 1.14.3、1.14.4 的多监听生命周期，以及把同端口绑定到不同 IP 后的复制交付和转发。Xray 26.10.31 已通过复制 API 把 VLESS/TLS 的回落改绑到副本内同端口、不同 IP 的 HTTP 监听。Agent 应用后，未认证请求返回 407，认证请求经正确出站完成实际收发。原生与常规复制回归均连续通过两轮。Xray 26.10.31 和 sing-box 1.14.3、1.14.4 已从控制面经 Agent 验收单独移除监听。移除后原 TCP 端口不可连接，其他监听仍能转发，回滚后恢复原监听并继续隔离凭据。验收覆盖应用完成后的行为。

模块 3 已补齐 TCP Raw HTTP 模板与 Xray gRPC 多流的已验收路径。gRPC 模式在同一核心两个监听上分别通过 Agent 应用后的流量验证。TCP Fast Open、Keepalive、PROXY v1/v2 与 UDP 选项已在相关固定版本分别验收到实际握手、内核套接字或空闲超时行为。跨 MTU 分片和其他传输、安全缺口仍开放，详见验收表。

模块 4 的策略编辑器已修复新增连接器后无法删除的问题。空的可选字段曾被当作未知扩展，误将删除按钮禁用。两条单工作进程回归验证了取消删除、确认删除与保存，以及核心详情中的「尚未下发任务」状态和只读操作。路由和订阅模块仍需按上表验收。

服务端 TUN 已贯通监听库存、配置预览与发布、sing-box 原生检查及 Agent 领取。Agent 激活前会只读检查 TUN 设备；自动路由要求有效 `CAP_NET_ADMIN`，不具备时明确返回未应用，手工路由模式不因缺少该能力而被误拦。定向 Agent 与 HTTP 用例通过。当前执行环境没有 `CAP_NET_ADMIN`，因此没有启动带自动路由的 TUN 核心或改动宿主路由；实际 TUN 创建、转发和系统路由仍需要隔离验收环境。复验命令：`scripts/go.sh test -p=1 ./internal/agent -run '^TestServerTUNPreflightChecksAutomaticRoutePrivilegeWithoutCreatingInterface$' -count=1` 与 `ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativeServerTUNPublicationReachesAgentValidation$' -count=1`。

模块 5 的 OpenVPN 客户端已接入 sing-box endpoint 类型、表单、默认/规则去向、多监听共享渲染及推送 DNS 配置。1.14.4 原生配置检查覆盖共享 endpoint、两监听路由、备用服务器列表和 DNS 引用；连接器表单回归通过，备用列表按核心 schema 与首选地址合并。服务端以 sing-box endpoint 接入监听模型，提供基础模式、传输、地址池和用户密码表单；双监听配置通过 1.14.4 原生 `check`，API 摘要隐藏静态密钥及控制信道密钥。本轮补齐服务端下发路由、DNS 服务器和默认路由的表单，拒绝非 IP 格式的 DNS 地址；前端 DOM、领域校验、库存 API 保存/读取及 sing-box 原生配置回归均通过。OpenVPN Agent 生命周期现有两层就绪证据：本机 Agent 直接应用 sing-box 1.14.4 用户认证 UDP 服务端与 1.14.3 客户端连接器，确认服务端 UDP 端口已绑定、客户端 SOCKS 监听可连接；另有 HTTP API 发布测试，配置经过草稿校验、发布队列和 Agent 下发后达到 `observed_conformant`，并确认 UDP 端口由进程占用。发布测试命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/cores/sing-box" ROUTEWEAVER_NATIVE_PROCESS_TESTS=sing-box scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativeOpenVPNPublicationActivatesThroughAgent$' -count=1`。随后 HTTP 隧道请求被重置，不能算流量验收；当前无 CAP_NET_ADMIN，未尝试启用系统网络接口。用户客户端 profile 可通过 sing-box JSON 导入 OpenVPN endpoint、备用服务器与 DNS 设置，sing-box 输出生成原生 `openvpn-client` endpoint 和 DNS server；1.14.4 原生 `check` 与输出后重新导入回归通过。源更新会记录 OpenVPN 选项差异且保留 endpoint 身份，集合预览保留可用配置并隐藏私钥/控制信道密钥。定向验收命令：`scripts/go.sh test -p=1 ./internal/importer -run '^TestSingBoxOpenVPNEndpointImportPreservesClientSettingsAndDNS$' -count=1`、`scripts/go.sh test -p=1 ./internal/conversion -run '^TestOpenVPNOptionsSurviveCollectionProcessingAndStayRedactedInStages$' -count=1`、`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestOpenVPNClientProfileRendersEndpointAndPushedDNS$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSourceRefreshReportsOpenVPNEndpointOptionChanges$' -count=1`。已加入受限 `.ovpn` 客户端导入：主远端放在连接地址，备用远端保存在备用列表；保留协议、TLS 内联材料、内联账号，以及静态密钥模式的内联密钥与方向。未知/未建模指令、外部密钥/认证文件路径及静态密钥与 TLS/账号混用明确拒绝。静态密钥导入、TLS 控制密钥方向映射和混合模式拒绝的定向 importer 回归通过（`scripts/go.sh test -p=1 ./internal/importer -run '^TestOpenVPN(InlineProfileImport|InlineStaticKeyImport|ImportRejectsMixedStaticKeyAndTLS)$' -count=1`）。已增加本人 OpenVPN TLS 入口的 `.ovpn` 下载，使用应用证明中的公开证书和该账号凭据；API 回归验证账号隔离、私钥不泄露及禁止缓存。已为保存的导入型 OpenVPN endpoint 增加 `.ovpn` 下载，支持当前可无损映射的 TLS/静态密钥材料、凭据和远端列表；不支持无损导出的配置会明确拒绝。API 回归验证账号隔离、secret redaction、no-store 和下载文件重新导入；单一 DOM 用例验证订阅页入口。静态密钥客户端配置还通过 sing-box 1.14.4 原生 `check`。定向命令：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestMyImportedOpenVPNProfileDownloadKeepsInlineCredentialsPrivate$' -count=1`、`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestImportedOpenVPNStaticKeyRendersClientEndpoint$' -count=1`、`pnpm --dir web exec vitest run src/openvpn-profile-download.dom.test.tsx --maxWorkers=1`。外部 OpenVPN 客户端实际隧道、Agent 应用、要求客户端证书的服务端监听和其他高级字段仍待验收。Hysteria v1 已通过隔离本机原生流量验收：Agent 应用 sing-box 1.14.4 用户密码监听，sing-box 1.14.3 客户端经分享链接导入，在测试 CA 下完成 HTTP 往返，详见对照表。Tailscale、OpenConnect 仍缺少一等工作流。每阶段只运行相邻模块的一轮定向回归，固定版本矩阵及全量门禁留到总验收。


### 2026-11-20 OpenVPN 证书闭环进展

平台为每个 OpenVPN TLS 用户生成独立 ECDSA 客户端证书。完整私钥保存在用户自己的 `platform-entries` 授权记录中，只在用户获授权的连接解析、客户端订阅和 `.ovpn` 下载路径中使用；服务端 `ServerPrincipal` 只保存 SHA-256 指纹，渲染时合并成 sing-box `peer_fingerprint` 并强制客户端证书校验。换证替换主体与用户材料；撤销会将主体从新草稿移除，因此需重新应用部署才会改变运行中核心的访问控制。

本轮定向检查通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestIssueOpenVPNClientCertificateKeepsPrivateIdentityUserScoped|TestMyOpenVPNEntryDownloadUsesAccountCredentialAndAppliedCertificate)$' -count=1`、`scripts/go.sh test -p=1 ./internal/render -run '^TestOpenVPNUserCertificatePinsAreRequiredOnServer$' -count=1`、`git diff --check`。本机 sing-box 1.14.4 Agent 双进程真实握手和 HTTP 隧道转发通过：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/cores/sing-box" ROUTEWEAVER_NATIVE_PROCESS_TESTS=sing-box scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeOpenVPNUserspaceAgentActivation$' -count=1`。该用例使用自签用户证书并按主体指纹验证。2026-12-01 复验通过：同一监听分别接受两个用户各自的证书和账号凭据，未登记证书不能建立隧道；移除用户并重新应用服务端配置后，旧证书被拒绝，另一用户仍能完成隧道请求。复验命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/cores/sing-box" ROUTEWEAVER_NATIVE_PROCESS_TESTS=sing-box scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeOpenVPNUserspaceAgentActivation$' -count=1 -timeout=4m`。


### 范围决定：AmneziaWG 暂不支持

用户决定不加入 AmneziaWG。本轮已撤销其领域模型、客户端配置 renderer、host-service 发布/Agent assignment 及相关验收代码；后续对齐任务不再要求实现该协议。3x-ui 功能矩阵中保留“不支持/范围排除”记录，避免把缺口误报为已实现。

### 2026-11-21 Xray 来源 CIDR 取反

Xray 服务器路由已支持 `NOT source-ip-cidr`，渲染为 `source: ["!<CIDR>"]`，只扩展到固定核心解析器确认为精确反向匹配的字段。Xray 26.10.31 的原生配置解析和 HTTPS 代理实流量正反用例通过：真实客户端来源位于被排除网段外时命中拒绝，位于被排除网段内时规则不命中并允许转发。定向命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/render -run '^(TestXrayServerInvertsNetworkAndIPVersionConditions|TestXrayInverseCIDRRouteRulesApplyToLiveTraffic)$' -count=1`。域名、端口及应用协议取反仍明确拒绝，因为 Xray 对应路由字段没有等价的反向语义。


### 2026-11-21 Xray 端口条件取反

Xray 服务端路由现在将 `NOT destination-port` 和 `NOT source-port` 精确换算为 1–65535 范围内的补集端口列表。输入中的重叠和相邻区间先合并；排除全部端口时不输出匹配规则。固定 Xray 配置解析和原生 HTTPS 代理流量回归通过：排除范围外端口触发拒绝，位于排除端口内的请求正常转发；来源端口取反也经实际代理流量验收。域名与应用协议取反没有对应的反向路由字段，继续明确拒绝。定向命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/render -run '^(TestXrayServerInvertsNetworkAndIPVersionConditions|TestXrayInverseCIDRRouteRulesApplyToLiveTraffic)$' -count=1`。

### 2026-11-22 客户端均衡策略按目标核心对齐

均衡策略表单按所选客户端列出真实支持的组类型与策略。Mihomo 可选 sticky-sessions，且渲染结果保留其策略值和成员；Xray 不再提供 Mihomo 专属策略，sing-box 不再提供负载均衡组。已有草稿在目标切换后若不兼容，保留原意并提示修正，不自动降级。Go renderer 回归、三项定向 DOM 回归和前端类型检查通过。Mihomo 1.19.32 锁定二进制通过 sticky-sessions 配置解析；新建五个 SOCKS 连接到同一目标的运行验收中，全部请求保持在同一个代理节点。固定二进制哈希和命令已记录在功能对齐验收表中。

### 2026-11-22 订阅格式查询参数

订阅根路径支持显式 `format=json`（sing-box）、`format=clash`（Mihomo）、`format=xray`、`format=config`、`format=links`/`plain` 和 `format=base64`。显式格式优先于 User-Agent 自动识别；不可用的冻结产物仍按已有规则拒绝。未知值、重复 format 参数和损坏的查询编码返回 400。自定义模板如 `/feed?sub={token}` 可附加 format 参数，模板原有查询参数继续参与匹配和令牌提取；其他额外参数仍不改变精确模板匹配。定向 HTTP 回归：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionTemplateDeliveryAndRevocation$' -count=1`。

### 2026-11-22 订阅账户期限响应头

有平台计量归属的订阅 `Subscription-Userinfo` 现始终包含 `expire`：无到期时间输出 `0`，有到期时间输出 Unix 时间戳；未绑定平台计量的外部订阅继续不返回该账单头。针对格式化接口的用例和外部订阅隔离回归通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestSubscriptionUserinfoExplicitlyRepresentsUnlimitedExpiry|TestPrivateExternalFeedDoesNotConsumePlatformServiceEligibility)$' -count=1`。

### 2026-11-22 Xray 用户来源地址

Xray 26.10.31 的 Agent 读取核心上报的在线来源地址，与现有用户流量快照一起按已应用主体、监听和账号映射到管理员状态页；该地址只表示来源 IP，不作为设备身份。定向原生验收先发现旧用例把静态 principal 放进部署草稿，未通过订阅路线和账号授权，核心正确拒绝了这些未授权凭据。测试夹具现通过已发布路线、服务授权和独立凭据完成正式发布。Xray 对 `127.0.0.1` 来源地址不记录在线 IP，因此实际用例将本地客户端绑定到 `127.0.0.2`，验证 26.10.31 Agent 观测、主体归属和上报到管理员实例状态的真实链路。命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativeStockXrayTrafficReachesInstanceState$' -count=1`。解析、API 主体边界、renderer 设置、DOM 和 TypeScript 定向检查亦通过。sing-box 活动连接来源地址的实现与边界见下方「sing-box 活动连接来源地址」记录；在线地址不是设备识别，也不提供设备数或唯一设备计数。

### 2026-11-22 sing-box 活动连接来源地址

sing-box 1.14.3/1.14.4 私有 Clash API 的活动连接元数据包含 `sourceIP` 与入站 `type/tag`，但不包含认证主体。Agent 现按活动监听去重采集来源 IP；控制面只接受当前应用清单中的监听和规范 IP，实例详情在核心流量表显示为“活动连接来源 IP”。该字段不归属用户，不代表设备身份或设备数。固定版本 Agent 与 HTTP 发布状态定向原生回归、核心流量详情 DOM 和 TypeScript 检查通过；未对 sing-box 用户身份作推断。

### 2026-11-22 订阅账户期限响应头

有平台计量归属的订阅 `Subscription-Userinfo` 现始终包含 `expire`：无到期时间输出 `0`，有到期时间输出 Unix 时间戳；未绑定平台计量的外部订阅继续不返回该账单头。针对格式化接口的用例和外部订阅隔离回归通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestSubscriptionUserinfoExplicitlyRepresentsUnlimitedExpiry|TestPrivateExternalFeedDoesNotConsumePlatformServiceEligibility)$' -count=1`。


### 2026-11-22 DNS 域名关键词规则

客户端 DNS 解析器选择规则增加域名关键词匹配。领域校验和顺序规则保留 exact、suffix、keyword 的优先级；Xray 输出原生 `keyword:`，sing-box 输出 `domain_keyword` 并通过锁定 1.14.4 schema 校验。Mihomo `nameserver-policy` 不支持该匹配形式，renderer 明确拒绝。定向领域和 renderer 回归、前端 TypeScript 检查通过。定向领域/renderer 回归、前端 TypeScript 检查和 sing-box 1.14.4 schema 检查通过。随后扩展正常 profile 保存、输出发布、订阅下载及本地核心请求的原生用例：Mihomo 1.19.32、sing-box 1.14.4、Xray 26.10.31 的精确域名/后缀选择均命中指定解析器；sing-box 与 Xray 的关键词选择也经指定解析器到达本地隔离 HTTP 后端。用例为 `TestNativePublishedClientDNSDomainRule`，全组定向原生运行通过。首次实测发现 sing-box 的路由 `resolve` 条件没有把关键词映射成 `domain_keyword`，请求绕过私有解析器；renderer 已修正，随后关键词子用例与完整组复验通过。


### 2026-11-22 托管 Xray Trojan 账户凭据

托管 Xray 现接受逐账户 Trojan 密码凭据，能力声明、监听渲染、受管配置验证和首次设置诊断同步支持 Trojan。运行时只接受 raw TCP、无 Flow、可选普通 TLS；校验 Trojan 密码唯一、email 身份唯一且逐项匹配账户绑定，拒绝 UUID 字段、重复密码、未映射身份和未验证传输。Xray 26.3.27-rw1 受管运行时通过本地原生明文/TLS 流量回归，验证账户租约、上下行主体计量和账户撤销。随后补上了控制面发布、Agent 应用、每账户订阅下载和真实 TLS/Trojan 回显的原生端到端验收：两个账户获得互不相同的密码，分别产生准确的上下行账本，错误密码被拒绝且不会增加用量。定向验收通过：`ROUTEWEAVER_MANAGED_XRAY_BIN="$PWD/runtimes/xray/bin/routeweaver-xray" ROUTEWEAVER_CORE_BIN_DIR="$PWD/bin/cores" ROUTEWEAVER_XRAY_BIN="$PWD/bin/cores/xray" ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativePublishedManagedTrojanAccountIsolation$' -count=1`。其他定向 renderer、runtime 和 UI 回归仍见上文。Trojan 是 Xray 的已弃用协议，不能据此声称协议完整对齐。


### 2026-11-22 Xray CIDR AND 语义边界复核

复核确认：Xray 的目标 CIDR 条件可能分别由同一域名解析得到的不同地址满足。将部分重叠或不相交的两个 CIDR OR 集合折叠为单一交集，会改变 AND 在多 DNS 答案下的判断，因此客户端和服务端都不应这样编译。客户端 renderer 的有序策略回归明确验证这类输入返回空产物（由上层报告不支持）；集合包含关系仍可精确收窄，证明为空的分支会被省略，展开工作预算耗尽则保持拒绝。旧计划中“补齐非包含目标 CIDR”的描述不表示可以放宽此边界，仍需找到保留多答案语义的核心表达，否则作为明确不支持项。固定 Xray 26.10.31 和 26.3.27 的其余客户端 CIDR 路由用例通过本机流量验收；对应规则夹具只保留可证明等价的集合包含关系。

定向命令：`scripts/go.sh test -p=1 ./internal/render -run '^TestXrayFullConfigPreservesOrderedPolicy$' -count=1`；固定 Xray 原生客户端流量：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_XRAY_BIN="$PWD/bin/cores/xray" ROUTEWEAVER_CLIENT_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/render -run '^TestNativeXrayFullClientRoutesCIDRTraffic$' -count=1`。两个版本（26.10.31、26.3.27）分别通过；`git diff --check` 通过。完整门禁未运行。

### 2026-11-22 Xray 客户端健康组备用节点

客户端 profile 的 Xray `url-test` 与 `load-balance` 健康策略组可配置一个固定的组外备用节点，渲染为原生 balancer `fallbackTag`。领域校验要求备用节点存在、未列为组内候选且不启用自动成员筛选；Mihomo/sing-box 明确拒绝此 Xray 专属字段。固定 Xray 26.10.31 与 26.3.27 均通过生成配置原生检查。API 回归覆盖保存、发布、订阅下载并核对 `fallbackTag`，DOM 回归覆盖选择和保存，领域/渲染回归覆盖引用和不支持目标。新增客户端原生进程验收验证两个组内代理的 HTTPS 探测均失败后，订阅客户端请求确实经备用代理到达本地 HTTP 源站，组内代理未承载该请求；Xray 26.3.27 与 26.10.31 均通过。

定向命令：`scripts/go.sh test -p=1 ./internal/domain ./internal/render ./internal/httpapi -run '^(TestXrayClientHealthFallbackEndpointMustBeOutsideStaticGroup|TestXrayClientExportsHealthAndRoundRobinGroups|TestNonXrayTargetsRejectXrayFallbackEndpoints|TestNativeXrayClientHealthGroupConfiguration|TestPublishedXraySubscriptionPreservesHealthTestGroup)$' -count=1`，`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_XRAY_BIN="$PWD/bin/stock-cores/xray-26.3.27-linux-amd64" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeXrayClientHealthGroupUsesFallbackWhenAllProbesFail$' -count=1`，并将 `ROUTEWEAVER_XRAY_BIN` 指向 `xray-26.10.31-linux-amd64` 重跑同一用例；UI DOM、前端类型检查和 `git diff --check` 亦通过。


### 2026-11-22 sing-box 远程规则下载引擎选择

sing-box 远程规则文件下载现在可选择 Go（默认）或 Apple 系统原生 HTTP 实现。profile 字段通过领域校验、API 保存读取、编辑器提交和 renderer 输出贯通；Mihomo 不接受该 sing-box 专属选项。固定 sing-box 1.14.4 原生配置检查接受 `engine: apple`。DOM 和 TypeScript 检查通过。当前环境不能运行 Apple 原生网络实现，因此没有记录 Apple 平台运行行为已验收；Go 引擎的实际 HTTP/2 规则下载与自定义请求头传输已有独立本机夹具证据。

定向检查：`scripts/go.sh test -p=1 ./internal/domain ./internal/render ./internal/httpapi -run '^(TestRemoteRuleResourceHTTPClientOptionsAreProfileScopedAndValidated|TestRemoteRuleDownloadTLSInlineClientCertificatePair|TestRemoteRuleResourcesDownloadThroughSelectedRoute|TestRemoteRuleResourceDownloadRoutePersistsAndRejectsMissingReferences)$' -count=1`；`ROUTEWEAVER_SINGBOX_1_14_4_BIN="$PWD/bin/stock-cores/sing-box-1.14.4-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxRemoteHTTPClientIsolationOptionsOn144$' -count=1`；`pnpm --dir web exec vitest run src/profile-runtime-numeric.dom.test.tsx -t 'sets the proxy route used to download a remote rule file' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`。

### 2026-11-22 远程规则下载 TLS 覆盖

Profile 级 sing-box 远程规则下载现可设置 TLS SNI、ALPN、最低/最高协议版本及是否跳过证书验证。校验只允许 HTTPS 资源，拒绝无效主机名、重复/空 ALPN、未知版本和倒置版本范围。Renderer 输出 sing-box `http_client.tls` 原生字段；HTTPS 下载编辑器支持这些选项，并在启用跳过证书验证时显示其安全影响。Profile API 保存/读取、编辑器 DOM、领域和 renderer 定向回归通过。sing-box 1.14.4 原生配置检查通过；本机 HTTPS/HTTP2 行为测试继续验证正常 CA 验证、替换 SNI `example.com`、协商 ALPN `h2`、TLS 1.2–1.3 范围及实际 HTTP/2 请求。

验收命令：`scripts/go.sh test -p=1 ./internal/domain ./internal/render ./internal/httpapi -run '^(TestRemoteRuleResourceHTTPClientOptionsAreProfileScopedAndValidated|TestRemoteRuleDownloadTLSInlineClientCertificatePair|TestRemoteRuleResourcesDownloadThroughSelectedRoute|TestRemoteRuleResourceDownloadRoutePersistsAndRejectsMissingReferences)$' -count=1`；`ROUTEWEAVER_SINGBOX_1_14_4_BIN="$PWD/bin/stock-cores/sing-box-1.14.4-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxRemoteHTTPClientIsolationOptionsOn144$' -count=1`；`ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/cores/sing-box" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxDownloadsRemoteRuleSetUsingHTTP2$' -count=1`；`pnpm --dir web exec vitest run src/profile-runtime-numeric.dom.test.tsx -t 'sets the proxy route used to download a remote rule file' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`。远程规则 TLS 另外支持 PEM 受信证书、目标设备证书路径、Base64 编码的证书公钥 SHA-256 pin，以及客户端证书/私钥的内联 PEM 或目标设备文件路径。sing-box 1.14.4 本机 HTTPS/HTTP2 行为测试分别通过 CA、pin 和要求客户端证书的 mTLS 三种路径；mTLS 源站确认收到指定客户端身份。领域测试验证内联 cert/key 配对，profile API、界面和原生 schema 检查验证路径配对。配置不能同时选择 CA 与 pin，服务端拒绝冲突，界面在信任方式切换时清除另一组字段。ECH 也已支持公共配置 Base64 或设备路径及查询域名，并复用领域现有 RFC 9849 列表校验；ECH 与 TLS 1.2 及更低最高版本组合会被拒绝。本地 sing-box 1.14.4 HTTP/2 验收复用服务端 `GenerateListenerECHPair` 生成的临时密钥，ECH 服务器实际确认 `ECHAccepted` 并返回规则文件。uTLS 与 Apple 引擎支持边界已由后续 2026-11-22 记录补齐；Apple 平台实际网络行为仍未验收。证书 pin 编码与 TLS 字段限制遵循 [sing-box TLS 文档](https://sing-box.sagernet.org/configuration/shared/tls/) 和 [HTTP client 文档](https://sing-box.sagernet.org/configuration/shared/http-client/)。

### 2026-11-22 远程规则下载 ECH

sing-box 远程规则 HTTPS 下载现可使用 RFC 9849 公共 ECH 配置 Base64 或目标设备配置文件，并设置 ECH 配置查询域名。界面明确区分公共 `ECH CONFIGS` 和不可填写的私钥 `ECH KEYS`。领域校验复用现有的 RFC 9849 ECH Config List 检查，要求配置与路径二选一，并要求 TLS 最低/最高版本均不低于 1.3。Renderer 输出 sing-box `http_client.tls.ech`。Profile API、DOM 和类型检查通过。固定 1.14.4 schema 检查通过；HTTP/2 本地实流测试同时下载 CA 信任、SPKI pin 与 ECH 三种不同资源，ECH 子请求由本地 sing-box 生成的临时配置与私钥服务，验证服务端 TLS 状态 `ECHAccepted=true` 后才计为成功。

验收命令：`scripts/go.sh test -p=1 ./internal/domain ./internal/render ./internal/httpapi -run '^(TestRemoteRuleResourceHTTPClientOptionsAreProfileScopedAndValidated|TestRemoteRuleDownloadTLSInlineClientCertificatePair|TestRemoteRuleResourcesDownloadThroughSelectedRoute|TestRemoteRuleResourceDownloadRoutePersistsAndRejectsMissingReferences)$' -count=1`；`ROUTEWEAVER_SINGBOX_1_14_4_BIN="$PWD/bin/stock-cores/sing-box-1.14.4-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxRemoteHTTPClientIsolationOptionsOn144$' -count=1`；`ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/cores/sing-box" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxDownloadsRemoteRuleSetUsingHTTP2$' -count=1`；`pnpm --dir web exec vitest run src/profile-runtime-numeric.dom.test.tsx -t 'sets the proxy route used to download a remote rule file' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`。uTLS 已实现并通过真实下载夹具；Apple 不兼容的 ECH/uTLS/SNI/客户端证书组合会被拒绝，Apple 平台实际网络行为仍未验收。


### 2026-11-23 远程规则 HTTP/3 下载验收

补验 sing-box 远程规则资源的 HTTP/3 下载路径。固定 sing-box 1.14.3 与 1.14.4 分别通过本地 TLS/QUIC HTTP/3 服务端夹具获取规则文件，断言服务端实际收到 HTTP/3 请求；配置同时带有 HTTP/3 初始数据包大小与关闭路径 MTU 发现选项。这个证据确认两版本能通过该下载路径取回资源，不代表抓包测得包长或 MTU 行为。HTTP/2 的实际下载和 TLS 信任、ECH、mTLS 仍按前述记录单独验收。

命令：`ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/stock-cores/sing-box-1.14.3-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxDownloadsRemoteRuleSetUsingHTTP3$' -count=1`；`ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/stock-cores/sing-box-1.14.4-linux-amd64" ROUTEWEAVER_SINGBOX_EXPECTED_VERSION=1.14.4 scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxDownloadsRemoteRuleSetUsingHTTP3$' -count=1`。两项通过。首次用 1.14.4 二进制调用默认版本断言时，测试按设计拒绝了错误的 1.14.3 版本标签；显式指定期望版本后通过。

### 2026-11-22 远程规则下载 uTLS 与 Apple TLS 边界

sing-box Go 下载引擎现支持固定 schema 中的 uTLS 指纹选择，领域校验拒绝未知指纹，renderer 输出原生 `tls.utls`。Apple 系统原生引擎不支持 uTLS、ECH、禁用 SNI 或客户端证书；领域层会拒绝这些组合，编辑器保留配置可见并提示切换引擎或清除不兼容项。uTLS 说明明确指出它是 ClientHello 模拟，不代表真实浏览器，也不保证避免识别。定向领域/renderer 回归、Web 类型检查和 profile 编辑 DOM 测试通过；sing-box 1.14.4 原生 schema 检查通过。实际 sing-box HTTP/2 规则下载夹具同时启用 `chrome` uTLS 指纹、mTLS 客户端身份，并下载 ECH 配置；握手、客户端证书校验及 ECH 接受断言均通过。Apple 原生引擎行为未在 Apple 平台上验收。

验收命令：`scripts/go.sh test -p=1 ./internal/domain ./internal/render ./internal/httpapi -run '^(TestRemoteRuleResourceHTTPClientOptionsAreProfileScopedAndValidated|TestRemoteRuleDownloadTLSUTLSIsEngineScoped|TestRemoteRuleDownloadTLSInlineClientCertificatePair|TestRemoteRuleResourcesDownloadThroughSelectedRoute|TestRemoteRuleResourceDownloadRoutePersistsAndRejectsMissingReferences)$' -count=1`；`ROUTEWEAVER_SINGBOX_1_14_4_BIN="$PWD/bin/stock-cores/sing-box-1.14.4-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxRemoteHTTPClientIsolationOptionsOn144$' -count=1`；`ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/cores/sing-box" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxDownloadsRemoteRuleSetUsingHTTP2$' -count=1`；`pnpm --dir web exec vitest run src/profile-runtime-numeric.dom.test.tsx --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`。


### 2026-11-22 订阅快照导入服务器健康检查组

来源设置现在可将当前账号已接收的订阅节点快照显式复制到服务器部署草稿，并加入选定健康检查组。自动跟进默认关闭；用户可在已导入来源上单独启用。服务端快照读取按当前账号隔离，拒绝已停用的来源，校验快照与每个节点的 owner，审计失败时不披露，使用 `Cache-Control: no-store`，且不返回 URL 或原始订阅内容。导入用来源、快照、健康组和节点身份的确定性 64 位哈希派生连接器 ID，并在碰撞时拒绝导入；重复导入替换该来源先前导入的组成员并保留其他成员。无可用协议、快照过期、组少于两个成员或身份冲突均明确失败。

定向检查通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestAcceptedSourceSnapshotRevealIsOwnerScopedAndOmitsFeedInput|TestAdminOperationsOpenAPI)$' -count=1`、`scripts/go.sh test -p=1 ./internal/render -run '^TestServerHealthBalancerRendersForFixedCores$' -count=1`、`pnpm --dir web exec vitest run src/server-policy-editor.dom.test.tsx -t 'imports only an accepted account-owned subscription snapshot' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。此项只冻结当前快照，不提供核心直接访问订阅 URL 或自动同步。

### 2026-11-22 普通核心额度授权同步

普通 Xray/sing-box 的已审核授权计划现按分钟检查周期内计量账本。额度达到后，控制面经既有发布与 Agent 确认链路撤下该用户主体；账号停用锁存到当前计费周期；人工周期重置后恢复，若管理员提高额度且当前用量低于新额度也会提前恢复。账本读取失败不按零处理。状态页只展示停用账号数量，不暴露账户 ID。该路径是采样后的配置变更，核心没有实时额度拦截能力；已下载的静态配置也不能由此即时撤销。

定向 HTTP/API 回归通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestStockQuotaProjectionLatchesUntilCycleReset|TestAuthorizationScheduleFingerprintChangesWithSchedule|TestAuthorizationScheduleReadRequiresCurrentReviewedDraft|TestStockPublicationAuthorizationBoundaries)$' -count=1`。Xray 26.10.31 与 sing-box 1.14.4 的本机双核心 Agent 用例通过：`ROUTEWEAVER_CORE_BIN_DIR="$PWD/bin/cores" ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray,sing-box scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativePublishedStock(Xray|SingBox)AutomaticAuthorizationSync$' -count=1`。该用例真实验证额度达标后 Alice 被拒、Bob 仍可连接，周期重置应用后 Alice 恢复。前端 `pnpm --dir web exec tsc --noEmit --pretty false` 和 `git diff --check` 通过。未运行完整验证门禁。

### 2026-11-22 sing-box 私有来源地址路由条件

规则编辑器新增 sing-box 专属「来源/目标 IP 为非公网地址」条件，领域模型严格要求条件不带值或子条件，renderer 分别输出原生 `source_ip_is_private: true` 与 `ip_is_private: true`。Xray 与 Mihomo 对已有/新建此条件均明确拒绝，不做近似转换；切换到不兼容目标时编辑器会在条件旁直接说明原因。表单以说明性只读值呈现，不创建虚假的匹配值输入。

定向验收通过：`scripts/go.sh test -p=1 ./internal/domain -run '^TestPrivateIPMatchHasNoValueOrChildren$' -count=1`、`scripts/go.sh test -p=1 ./internal/render -run '^(TestSourceIPPrivateRuleIsSingBoxOnly|TestStockSingBoxMultipleListenersKeepIndependentRoutes)$' -count=1`、`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxPrivateIPRouteConditionsBlockLocalHTTP$' -count=1`、`pnpm --dir web exec vitest run src/profile-intent.dom.test.tsx -t 'private (source IP predicate|IP rule)' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。1.14.4 原生客户端进程经 mixed 入口实测来源与目标条件均阻断本地 HTTP 请求，源站未收到连接。


### 2026-11-22 客户端 sing-box DNS 规则动作

客户端分流规则新增 sing-box 专属「接管 DNS 请求」动作，输出原生 `hijack-dns`。领域校验只允许它用于规则动作，不允许作为默认去向或组成员；Xray/Mihomo 能力检查明确拒绝，不做近似渲染。规则编辑器只在 sing-box 目标提供此选项，并为切换到不兼容目标后的旧规则显示具体限制。领域、渲染、客户端能力拒绝、sing-box 1.14.4 原生配置检查、DOM 与 TypeScript 定向验收通过。另由固定 1.14.4 进程从 Mixed 入站接收 SOCKS5 UDP DNS 请求，确认 `8.8.8.8:53` 被接管至隔离的本地 DNS 上游并返回指定 A 记录。

验收命令：`scripts/go.sh test -p=1 ./internal/domain -run '^TestDNSHijackActionIsLimitedToRules$' -count=1`；`scripts/go.sh test -p=1 ./internal/render -run '^TestDNSHijackRuleActionIsSingBoxOnly$' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxClientDNSHijack(Configuration|Traffic)$' -count=1`；`pnpm --dir web exec vitest run src/profile-intent.dom.test.tsx -t 'DNS interception' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`；`git diff --check`。


### 2026-11-22 sing-box 网卡地址路由条件

sing-box 客户端与服务端规则现支持「网卡地址」条件，输入形式为 `网卡名=IP 网段`（例如 `eth0=192.0.2.0/24`），映射为原生 `interface_address`。固定 1.14.3/1.14.4 支持此字段；规则编辑器仅对 sing-box 开放。Xray/Mihomo 不具等价字段，领域预览按核心能力明确拒绝，不近似转换。领域校验覆盖网卡名、IPv4/IPv6 前缀与注入字符；服务端 API 保存、重读和部署审核均通过。sing-box 1.14.4 客户端真实流量测试将规则设为 `lo=127.0.0.1/8`，通过 SOCKS Mixed 入口访问本机 HTTP 源站时命中拒绝，源站未收到连接。固定版本客户端/服务端配置检查以及两个编辑器 DOM 与 TypeScript 检查通过。规则语义依据 [sing-box Route Rule 文档](https://sing-box.sagernet.org/configuration/route/rule/) 的 `interface_address` 字段（自 1.13.0 起，支持 Linux/Windows/macOS）。

定向验收命令：`scripts/go.sh test -p=1 ./internal/domain -run '^TestInterfaceAddressMatchRequiresAnInterfaceAndPrefix$' -count=1`；`scripts/go.sh test -p=1 ./internal/render -run '^(TestInterfaceAddressRouteIsSingBoxOnly|TestServerPolicyMatchesInterfaceAddressOnlyOnSingBox)$' -count=1`；`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestServerDeploymentInterfaceAddressPersistsAndValidatesThroughAPI$' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBox(ClientInterfaceAddressConfiguration|ServerInterfaceAddressPolicyConfiguration)$' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxRouteConditionsBlockLocalHTTP/interface$' -count=1`；`pnpm --dir web exec vitest run src/server-condition-editor.dom.test.tsx -t 'interface address' --maxWorkers=1`；`pnpm --dir web exec vitest run src/profile-intent.dom.test.tsx -t 'interface address' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`；`git diff --check`。


### 2026-11-22 Clash Verge 订阅格式识别

订阅自动识别增加 `clash-verge/v<版本>`、`Stash` 和 `Stash/<版本>`，映射到已冻结的 Mihomo 兼容配置；版本号允许官方格式中的 `v` 前缀。产品名要求完整匹配，未知近似名称不会进入该分支。显式 `format` 参数与管理员自定义 UA 匹配保持既有优先级。HTTP 交付回归先复现未知-UA 回退，再通过默认订阅路径及自定义模板验证 Clash Verge 收到 Mihomo 产物，未知产品名继续收到主格式。

定向验收：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionTemplateDeliveryAndRevocation$' -count=1`；`git diff --check`。用户代理依据 [Clash Verge 官方隐私说明](https://github.com/clash-verge-rev/clash-verge-rev/blob/dev/PRIVACY.md)（订阅请求使用 `clash-verge/v<版本>`）；Stash 到 Clash/Mihomo 格式的兼容关系另参考 [Clash Verge 兼容文档](https://github.com/ProjectClash/clash.md/blob/main/docs/guide/compatibility.md)。


### 2026-11-22 sing-box 客户端入口路由条件

Profile 分流新增“入口”条件：本地代理端口映射至生成的 `rw-mixed`，TUN 入站映射至 `rw-tun`。`tun` 条件要求同一 Profile 启用且配置了 TUN；UI 在未启用时禁选并提示。Xray 客户端配置只有 Mixed 入口，Mihomo 当前适配器没有对应映射，能力矩阵不开放并由 renderer 明确拒绝，不做假映射。该条件仅属于客户端 Profile；服务端策略会拒绝客户端入口标签，避免把生成的本机标签误用于远程监听。

定向验收：`scripts/go.sh test -p=1 ./internal/domain -run '^TestInboundMatchIsScopedToConfiguredClientIngress$' -count=1`；`scripts/go.sh test -p=1 ./internal/render -run '^(TestClientInboundRouteIsSingBoxOnly|TestServerPolicyRejectsClientInboundMatch)$' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxClientInboundRouteConfiguration$' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeSingBoxRouteConditionsBlockLocalHTTP/inbound$' -count=1`；`pnpm --dir web exec vitest run src/profile-intent.dom.test.tsx -t 'routes sing-box rules by the selected local ingress' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`；`git diff --check`。Mixed 实际流量命中入口条件并被拒绝；1.14.4 原生检查接受 Mixed 与 TUN 规则。TUN 系统流量未在当前受限环境运行。sing-box `inbound` 字段依据 [Route Rule 文档](https://sing-box.sagernet.org/configuration/route/rule/)；该字段选择入站 tag。


### 2026-11-22 Xray HTTP 请求属性路由

客户端完整配置的规则条件新增 HTTP 请求属性，可匹配普通 HTTP 请求头及 Xray 支持的 `:method`、`:path` 伪头。UI 使用“属性名 + 包含文本”，文本会作为字面量转义后编译为 Xray `attrs` 正则；依赖流量嗅探。Xray 以外目标通过能力校验明确拒绝。相同属性名的 AND 组合没有通用等价编译，renderer 会拒绝，不静默改变优先级。

定向验收通过：`scripts/go.sh test -p=1 ./internal/domain -run '^TestHTTPHeaderMatchRequiresValidNameAndText$' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^(TestXrayFullConfigRendersHTTPHeaderMatches|TestNativeXrayFullClientHTTPHeaderMatchConfiguration|TestNativeXrayHTTPHeaderRouteBlocksMatchingPath)$' -count=1`；`pnpm --dir web exec vitest run src/profile-intent.dom.test.tsx -t 'edits Xray HTTP request attribute conditions' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`；`git diff --check`。固定 Xray 26.3.27 与 26.10.31 均接受原生配置；原生流量用例分别验证 `:path=/blocked` 请求被拒且未到本地源站，其他路径仍由默认出口到达源站。


### 2026-11-22 Xray 客户端健康组备用切换复验

功能矩阵此前将此项列为“仅服务端实测”。当前工作区已有客户端原生流量用例，本轮使用固定 Xray 26.10.31 二进制复验通过：两个健康组代理的探测均返回失败后，客户端 Mixed 入站请求通过组外固定备用代理到达隔离 HTTP 源站，组内代理未收到目标流量。

验收命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeXrayClientHealthGroupUsesFallbackWhenAllProbesFail$' -count=1`。


### 2026-11-22 Xray 服务端本地入站 IP 路由条件

服务端规则新增 Xray 专属「本地入站 IP 网段」条件，编译为 Xray `localIP`。它匹配连接到达的监听本地地址，可在多 IP 监听间分流；UDP 按监听绑定地址匹配。此条件不是物理网卡名称匹配，sing-box 无对应语义，表单与 renderer 均明确拒绝。AND 的本地地址 CIDR 交集只保留可证明的包含关系，NOT 没有受验证的反向字段映射而会拒绝。

定向验收通过：`scripts/go.sh test -p=1 ./internal/domain -run '^TestLocalIPMatchRequiresAValidPrefix$' -count=1`；`scripts/go.sh test -p=1 ./internal/render -run '^TestServerPolicyMatchesLocalInboundIPOnlyOnXray$' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeXrayServerRoutesByLocalInboundIP$' -count=1`；`pnpm --dir web exec vitest run src/server-policy-editor.dom.test.tsx -t 'edits Xray local inbound IP conditions' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`；`git diff --check`。Xray 26.10.31 同核心两监听的实际流量验证了 127.0.0.1 入口被拒绝、127.0.0.2 入口仍能经默认出口到达隔离 HTTP 服务。

语义依据：[Xray Routing RuleObject 的 `localIP`](https://xtls.github.io/en/config/routing.html)；文档注明它按本地入站 IP 匹配，UDP 使用监听 IP。


### 2026-11-22 Xray 本地入站 IP 条件控制面闭环

补齐本地入站 IP 条件的 API 验收：通过部署草稿 reveal、带 `If-Match` 保存、重新读取以及 validate，确认 `local-ip-cidr` 在持久化和审核后仍存在且目标 Xray 接受该配置。

验收通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestXrayLocalInboundIPPolicySurvivesDeploymentReview$' -count=1`。该用例补充控制面路径证据；实际路由命中/未命中由前述 Xray 26.10.31 双监听原生流量用例验证。


### 2026-11-22 Xray VLESS 路由号条件

控制面闭环补充：VLESS 路由号条件通过部署草稿 reveal、带 revision 的保存、重新读取和目标核心预检；`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestXrayVLESSRoutePolicySurvivesDeploymentReview$' -count=1` 通过。

服务端条件编辑器新增 Xray 专属「VLESS 路由号」，支持 0–65535 的单值或范围，编译为原生 `vlessRoute`。sing-box 无此匹配语义，渲染时明确拒绝。AND 支持多个路由号范围的精确交集；NOT 仍因缺少已验证的反向语义而拒绝。范围交集的渲染、API 保存/读取/预检及双版本 Xray 实流证据见下方「Xray VLESS 路由号范围交集」。该条件只配置服务端匹配，不改写账号 UUID；客户端需将同一基础 UUID 的第 7–8 字节设置为目标编号。

定向验收通过：`scripts/go.sh test -p=1 ./internal/domain -run '^TestVLESSRouteMatchAcceptsBoundedRouteNumbers$' -count=1`；`scripts/go.sh test -p=1 ./internal/render -run '^TestServerPolicyMatchesVLESSRouteOnlyOnXray$' -count=1`；`pnpm --dir web exec vitest run src/server-policy-editor.dom.test.tsx -t 'edits Xray VLESS route number conditions' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeXrayServerRoutesByVLESSRouteNumber$' -count=1`；`git diff --check`。Xray 26.3.27 和 26.10.31 实际流量证明编号 0 被拒绝、编号 14 到达隔离 TCP 回显目标；26.10.31 测试只为原生 loopback 目标策略显式允许 127.0.0.1/32。

语义依据：[Xray Routing RuleObject 的 `vlessRoute`](https://xtls.github.io/en/config/routing.html#ruleobject)。


### 2026-11-22 按认证账户进行服务端分流

补齐服务端规则按认证账户匹配的证据。分流条件存储稳定的 subject ID，不使用显示名或密码。部署 API 的 reveal/save/reveal/validate 闭环保留账户条件和监听认证配置；Xray 26.10.31 与 sing-box 1.14.4 原生实流分别验证目标账户命中拒绝、另一账户同目标放行、目标账户访问另一目标仍放行。两核心的用例已加入 `native-cores.sh` 的运行门禁，确保被选中的核心必须实际执行该用例。

定向验收通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestServerPrincipalPolicySurvivesDeploymentReview$' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray,sing-box scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeServerRoutesByAuthenticatedPrincipal$' -count=1 -v`；`python3 scripts/test_client_native_gate.py`（22 项）；`python3 -m py_compile scripts/test_client_native_gate.py`；`git diff --check`。单独的 UI 条件编辑器 DOM、renderer 和 TypeScript 定向验收见相邻账户条件实现记录。


### 2026-11-22 Hiddify 订阅格式识别

订阅自动识别现在将精确的 `HiddifyNext` UA（含可选数字版本）映射到已经发布的 sing-box 兼容产物；只有产物存在时才会交付，显式格式参数和管理员自定义匹配继续优先。近似 UA 不会误匹配。定向 HTTP 回归通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionTemplateDeliveryAndRevocation$' -count=1`。

格式依据 Hiddify 官方发布记录：Hiddify v5 基于其 sing-box 1.15 分支，更新订阅时使用无版本的 `HiddifyNext` User-Agent；v4 的已知 User-Agent 示例为 `HiddifyNext/<版本>`。[Hiddify v5 更新记录](https://github.com/hiddify/hiddify-app/discussions/2487)、[Hiddify v4 兼容问题记录](https://github.com/hiddify/hiddify-manager/issues/5554)。此项只选择已有 sing-box 订阅产物，未宣称对 Hiddify 各版本进行原生启动验收。


### 2026-11-22 NekoBox 默认 Clash.Meta 订阅识别

自动识别可匹配 NekoBox Android/PC 的版本化 UA；默认 `(Prefer ClashMeta Format)` 交付已发布的 Mihomo 产物。若 UA 显式携带 `(Prefer sing-box Format)`，则交付已发布的 sing-box 替代产物。两个分支都校验产品名、平台、版本和完整格式声明，管理员自定义 UA 规则优先，近似名称、未知偏好或缺少替代产物不会误选。HTTP 定向用例：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionTemplateDeliveryAndRevocation$' -count=1`。

格式依据 NekoBox 上游发布的默认 UA 示例 `NekoBox/Android/1.2.7 (Prefer ClashMeta Format)`；当前上游源码将其作为默认 User-Agent，订阅设置还允许填写自定义 User-Agent。[上游发布消息](https://t.me/s/Matsuridayo?before=219)、[上游默认 UA 常量](https://github.com/MatsuriDayo/NekoBoxForAndroid/blob/main/app/src/main/java/io/nekohasekai/sagernet/ktx/Nets.kt)。sing-box 偏好分支只识别 UA 明确携带的完整标记；尚未验证 NekoBox 是否提供内建格式选择器来生成该标记。


### 2026-11-22 NekoBox sing-box 订阅偏好交付

订阅 UA 检测现在在管理员自定义匹配之后识别精确的 NekoBox Android/PC 版本 UA `(Prefer sing-box Format)`，仅交付已冻结的 sing-box 替代产物；显式 Clash.Meta 偏好继续交付 Mihomo。未知偏好、近似版本/产品名或缺少替代产物时不会切换格式。当前 NekoBox 上游代码默认发送 Clash.Meta 偏好 UA，并允许自定义 User-Agent；本分支处理自定义 UA 明确携带的 sing-box 偏好标记，不将其描述为 NekoBox 内建的格式选择器。[NekoBox 订阅说明](https://github.com/hawkff/NekoBox)。

定向 HTTP 验收：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionTemplateDeliveryAndRevocation$' -count=1`；覆盖 Android/PC 的 sing-box 与 Clash.Meta 偏好、错误偏好、管理员自定义规则优先、默认及自定义模板路径，以及 User-Agent `Vary`。未进行 NekoBox 桌面/Android 客户端安装导入验收。

### 2026-11-22 账户批量管理进展

批量编辑用户的“分配服务方案”现可处理已有和未设置个人授权的账户。已有授权仅切换方案并保留期限、周期和个人设置；没有个人授权时从当前时刻建立授权，按方案周期设置锚点。若账户已有历史账本，则新授权沿用累计用量，不重置周期。方案及所有用户在单一存储事务中校验，失败整批回滚。定向 HTTP 回归覆盖租户越权、未知方案、缺失用户时零变更、已有授权字段保留、新授权周期锚点、历史账本保留及审计；批量用户 DOM 回归验证所选用户与方案请求；管理 OpenAPI 契约说明首次授权与历史用量语义，并由契约回归检查。命令：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestBatchUserServiceAssignment$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestAdminOperationsOpenAPI$' -count=1`、`pnpm --dir web exec vitest run src/users-inventory-read-recovery.dom.test.tsx -t 'assigns a service plan' --maxWorkers=1`。账户模块仍在进行中，设备身份、剩余客户端交付及数据面限额等其他矩阵项未因此关闭。

订阅输出的 HWID 名额在 UI 中标为“订阅拉取名额”：客户端需主动发送 `X-HWID`，限制仅作用于配置获取，不终止已导入配置的连接。账号服务的在线 IP 限制仍按多个公开入口的客户端 IP 合并去重执行，两种限制不互相替代。定向 DOM 回归验证上述说明与限额保存：`pnpm --dir web exec vitest run src/output-access-boundary.dom.test.tsx -t 'subscription device policy' --maxWorkers=1`。


### 2026-11-22 周期锚点前的授权行为

用户确认：如果授权开始时间早于周期锚点，锚点前不提供服务，也不消耗额度；授权与周期额度从锚点开始生效。不存在需要结转的“介绍期”用量。既有历史账本保持原样，不回算、不删除、不退款。账户服务策略、普通订阅发布、准入字节预算以及锚点后恢复均有定向测试；针对未知或过期预留，仍先结清可审计用量，再关闭准入，避免重复计量。存在用量、计量、准入或重置历史后，授权周期起点与重置规则不可再更改；策略预览明确阻止，避免重新归类历史用量。 有效策略读模型在未开始期间将有效额度、在线/IP/连接限制、速率和路由授权清零；套餐明细仍保留供管理审阅。锚点时这些有效值才恢复。

定向验收：`scripts/go.sh test -p=1 ./internal/service ./internal/httpapi -run '^(TestEntitlementDoesNotServeBeforeItsCycleAnchor|TestFutureCycleAnchorOverviewDoesNotExposeEffectiveQuota|TestFutureCycleAnchorControlsStockPublicationBoundary)$' -count=1`；`scripts/go.sh test -p=1 ./internal/store -run '^TestFutureAnchor' -count=1`；`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestFutureCycleAnchorControlsStockPublicationBoundary|TestStockPublicationAuthorizationBoundaries|TestEntitlementCycleEditWithUsageHistoryReturnsReviewBlocker)$' -count=1`。上述定向检查通过；未运行完整门禁。

### 2026-11-22 Happ 订阅格式

已实现独立 Happ 路径、显式 format=happ、Happ/<version> UA 选择、订阅页和账户访问页的 Happ 下载入口。URI 列表标准 Base64 编码，并将 socks5:// 投影为 socks://；HTTP/HTTPS 或未知 URI 会使整份订阅返回 409，避免 s-ui 参考转换中的静默节点删除。定向回归通过：scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestHapp|TestSubscriptionTemplateDeliveryAndRevocation|TestOutputShareLinksFreezeReviewedNodesAndRespectRotation)$' -count=1。未验证真实 Happ 客户端导入。

### 2026-11-22 Xray 子监听规则回落订阅投影

已存在的稳定监听 ID 关联与同核心/同服务器校验继续作为目标身份依据。补齐订阅连接投影：从目标子监听对应的唯一 Xray 回落规则带入 SNI、ALPN 和 HTTP 路径；路径可写入 WebSocket、HTTP Upgrade 或 TCP HTTP 头。目标路径无法由客户端传输表达时，或一个子监听被多个选择规则命中时，订阅明确拒绝，不生成无法命中回落规则的链接。复制部署仍重映射规则和默认回落的子监听 ID。

定向验收通过：`scripts/go.sh test -p=1 ./internal/domain -run '^TestPrincipalProjection' -count=1`、`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^(TestXrayFallbackResolvesSiblingListenerByStableID|TestVLESSShareLinksPreserveFallbackRuleClientParameters)$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestCopyDeploymentInventoryRemapsFallbackListenerReferences$' -count=1`。固定 Xray 26.10.31 与 26.3.27 均接受按稳定 ID 编译的双监听回落配置；分享 URI 导出并重新导入后 SNI、ALPN、WebSocket path 和 UUID 完整保留。该验收不代表任意 Xray 旧版本都能使用该配置。


### 2026-11-22 Xray Freedom 直连出站参数

已为单监听与一核心多监听增加 listener-scoped Freedom redirect 和 PROXY protocol v1/v2。领域验证限制目标格式、端口与协议版本；只有已验证版本的普通 Xray 可用，其他核心和版本明确拒绝。表单在路由高级区编辑，保存后传入既有部署渲染与 Agent 应用链。固定版 Xray 26.3.27/26.10.31 配置检查、Xray 26.10.31 HTTP 实流目标改写、双监听互不覆盖、DOM/TypeScript 与领域测试通过。剩余路由、客户端输出和任意上游字段仍按矩阵逐项推进。


### 2026-11-22 已记账授权的周期日历保护

授权周期政策已补齐历史账本保护：首次建立授权前仍可选择周期规则和未来锚点；授权存在已用额度、历史计量、准入预算或用量重置记录后，修改周期起点/模式/日期/时区会在预览中产生阻塞原因，应用和直接存储写入均拒绝。到期、暂停和非周期字段仍可独立编辑；拒绝更新不改写授权、用量和重置记录。重置历史保留后也继续冻结周期日历，避免把旧账本重新分组。

定向验收通过：`scripts/go.sh test -p=1 ./internal/store -run '^(TestEntitlementEditRejectsOpeningDraftAndPreservesCalendarExpiryAndUsage|TestEntitlementCycleCalendarCannotChangeAfterManualResetHistory|TestEntitlementEditAbsentCreationAdoptsDisplayedCycleWithoutLaterInitialization)$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestEntitlementCycleEditWithUsageHistoryReturnsReviewBlocker$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestBatchUserServiceAssignment$' -count=1`、`scripts/go.sh test -p=1 ./internal/store -run '^(TestFutureAnchor|TestEntitlementCycleCalendarCannotChangeAfterManualResetHistory)$' -count=1`。


### 2026-11-22 订阅授权边界与 Happ UA

所有公开订阅输出在交付前都会校验账号有效授权状态，包括不引用平台凭据的私有配置包。未开始、暂停、过期、额度耗尽或账务待核对的账号不能下载；不含平台凭据的私有配置仍不计入平台路线额度。HTTP 回归先复现并修复了未来周期锚点前无平台依赖订阅仍返回 200 的问题，并验证授权有效后下载正常。Happ 专用 UA 协商不再依赖可选的通用客户端格式探测开关；关闭通用探测时，明确的 Happ UA 仍获取 Happ 格式。Happ 不支持的节点仍整份拒绝。

定向验收通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestPrivateSubscriptionOutputHonorsFutureCycleAnchor|TestSubscriptionTemplateDeliveryAndRevocation|TestSubscriptionDeviceLimitCoversFeedVariantsAndCanBeManaged|TestHappFeedExplicitUAAndFailClosed|TestOutputAccessRequiresPersistedEnabledOwner|TestOutputShareLinksFreezeReviewedNodesAndRespectRotation)$' -count=1`。


### 2026-11-22 Happ UA 缓存隔离

含节点链接的标准订阅地址现在始终返回 `Vary: User-Agent`，覆盖普通客户端与 Happ 两种请求顺序，避免共享缓存跨客户端复用不同格式。专用 Happ 路径不依赖 UA，因此不需要该变体头；重复加入的 Vary 项会去重。定向回归覆盖两类 User-Agent。

验收通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestHappFeedExplicitUAAndFailClosed$' -count=1`。


### 2026-11-22 服务中心真实后端旅程

`service-center-backend.ui.spec.ts` 的 1440px 与 390px 两个浏览器场景均通过。用例使用隔离数据库和真实本地控制面：邀请用户登录，查看本人服务、线路、周期用量/重置，键盘操作获取订阅并核对真实下载字节，轮换选中的链接后确认旧链接被拒绝。它不依赖拦截 API 响应；该证据只覆盖这条用户旅程，不代替其他账户状态和核心原生边界验收。系统 Chrome 通过 `ROUTEWEAVER_CHROMIUM` 指定，未安装浏览器。

验收命令：`ROUTEWEAVER_CHROMIUM=/etc/profiles/per-user/isning/bin/google-chrome pnpm --dir web exec playwright test --project=chromium tests/service-center-backend.ui.spec.ts --workers=1`（2 项通过）。

2026-11-23 复验同一真实后端旅程，1440px 与 390px 两项均通过；复用既有验收，不扩展为全量 UI 测试。


### 2026-11-22 未知账户授权状态呈现

用户服务中心、总览、线路授权摘要和管理员授权策略表共用授权状态文案映射。后端返回未识别枚举时显示“状态未知”，空值显示“未设置”；已知的“额度已用尽”和“等待统计同步”保留具体文案，不会把未知状态伪装为开通。账户状态 DOM 回归覆盖未知及九种已知状态，前端 TypeScript 检查通过。

验收命令：`pnpm --dir web exec vitest run src/subscription-overview-status.dom.test.tsx --maxWorkers=1`（28 项通过）、`pnpm --dir web exec tsc --noEmit --pretty false`、`git diff --check`。


### 2026-11-22 Xray 路由实际 geodata 加载

固定 Xray 26.10.31 的原生路由检查现在使用该版本官方发布归档中的 `geoip.dat` 与 `geosite.dat`，通过 `XRAY_LOCATION_ASSET` 加载后解析平台生成的 `geoip:private` 和 `geosite:google` 规则。此项证明实际固定数据文件和渲染语法能够被核心加载，不代表对真实互联网地址的匹配流量验收。

验收命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_XRAY_ARCHIVE="$PWD/bin/stock-cores/xray-26.10.31-linux-amd64.download" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeXrayServerLoadsOfficialGeoData$' -count=1 -v`。


### 2026-11-22 订阅设备管理 API 契约

订阅设备名额 API 之前已有处理器、UI 和租户/并发回归，但管理 OpenAPI 未列出这组公开操作。现在契约包含名额设置、设备列表、清空设备与移除单台设备；名额请求声明 0–64 范围，设备视图不包含内部指纹字段，单设备删除声明 `deviceId` 参数及缺失设备响应。接口继续依赖客户端主动提供的 `X-HWID`，该标识不被视为可信硬件身份，也不能限制已导入配置的核心连接。

定向验收通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestAdminOperationsOpenAPI$' -count=1` 与 `scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionDeviceLimit' -count=1`。


### 2026-11-22 订阅创建与链接生命周期 OpenAPI

订阅页实际使用的预览、创建、列表、读取链接、发布、轮换和撤销 API，以及当前周期用量、拉取历史和 IP 采集开关，现均出现在管理 OpenAPI 中。请求和响应 schema 描述账户可见字段，不暴露订阅存储中的令牌、渲染凭据或令牌摘要；创建、读取访问链接、轮换、用量和含来源 IP 的响应注明 `Cache-Control: no-store`，并记录乐观并发使用的 `If-Match` 与过期预览冲突。鉴权后的 OpenAPI 回归逐一检查这些操作、响应状态和 bearer 链接的缓存策略。

定向验收通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestAdminOperationsOpenAPI$' -count=1`。


### 2026-11-22 sing-box 直连目标改写

sing-box 1.14.3/1.14.4 已支持监听级直连目标地址/端口改写。配置使用 `route-options`，只在规则选择该监听的直连出站时应用；代理出站和拒绝规则不会被改写，默认直连则由该监听的末尾选项处理。旧式 direct outbound 字段已由 sing-box 1.13 移除，因此未使用。

定向领域与 renderer 测试、监听范围及版本拒绝回归、Web 表单保存 DOM 测试和 TypeScript 检查通过。sing-box 1.14.3/1.14.4 原生 `check -c` 均通过；默认直连及显式直连规则的 mixed 入口真实请求均改写到本机测试后端。HTTP API 保存、重读和预检验收：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSingBoxDirectOverrideDeploymentSaveReadAndRender$' -count=1`。Agent 发布闭环见下方定向记录。命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/stock-cores/sing-box-1.14.3-linux-amd64" scripts/go.sh test -p=1 ./internal/domain ./internal/render -run '^(TestSingBoxDirectOptionsAreBoundedAndRequireAnEffect|TestSingBoxDirectOverrideIsListenerScopedAndVersionGated|TestSingBoxDirectOverrideIsRendered|TestNativeSingBoxDirectOverrideConfiguration|TestNativeSingBoxDirectOverrideChangesDestination)$' -count=1 -v`；`pnpm --dir web exec vitest run src/server-destination-policy.dom.test.tsx --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`。Agent 发布链路现已完成本地闭环：`TestNativeSingBoxDirectOverridePublicationThroughAgent` 将 sing-box 1.14.4 目标改写从部署预检、发布入队、Agent 领取与应用走到已认证 SOCKS 实流；请求原本连接虚构地址，受控本机 HTTP 后端收到改写后的路径，Agent 状态为 `observed_conformant`。未声称公网线路行为。命令：`ROUTEWEAVER_CORE_BIN_DIR="$PWD/bin/cores" ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=sing-box scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativeSingBoxDirectOverridePublicationThroughAgent$' -count=1 -v`。

依据：[sing-box 路由动作](https://sing-box.sagernet.org/configuration/route/rule_action/) 与[目标改写迁移说明](https://sing-box.sagernet.org/migration/#migrate-destination-override-fields-to-route-options)。

### 2026-11-22 规则级直连目标

路由规则现在可为直连动作指定目标地址和端口。服务器端校验拒绝代理/拒绝动作上的目标、无效地址或端口；客户端配置不支持该服务器规则字段时明确拒绝。用户启用按主体出口时，目标规则必须同时匹配主体，避免覆盖其他用户。规则级目标已接入路由编辑器、草稿保存、服务器部署 API 读取与预检，并在 Xray 为规则生成独立 Freedom 出站，在 sing-box 生成匹配的 `route-options`。sing-box 按主体的规则级目标与监听级默认目标同时配置时会明确拒绝，因为宽泛的用户默认路由会覆盖更具体的目标；单独使用任一作用域可用。

定向验收通过：领域目标验证、HTTP API 保存/读取/预检、路由编辑 DOM 测试及 `pnpm --dir web exec tsc --noEmit --pretty false`；Xray 26.10.31 真实 HTTP 代理请求仅对匹配规则改写到本机后端。sing-box 1.14.3/1.14.4 的真实流量同时验证监听默认目标与主体规则目标：匹配规则时命中规则目标，未命中时仍命中监听默认目标。实现先应用带规则排除条件的监听默认 `route-options`，再由具体规则覆盖；Agent 发布夹具也验证监听默认流量和规则命中流量分别抵达各自本机目标。Xray 规则目标发布闭环通过：`TestNativeXrayRuleDirectTargetPublicationThroughAgent` 覆盖草稿发布、Agent 应用、`observed_conformant` 上报及已认证 HTTP 代理请求抵达规则指定的 loopback 源站。命令：`ROUTEWEAVER_CORE_BIN_DIR="$PWD/bin/cores" ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativeXrayRuleDirectTargetPublicationThroughAgent$' -count=1 -v`；`ROUTEWEAVER_CORE_BIN_DIR="$PWD/bin/cores" ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=sing-box scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativeSingBoxDirectOverridePublicationThroughAgent$' -count=1 -v`。Xray 规则目标继承现有 Freedom 设置并覆盖规则目标地址/端口；任意上游出站选项仍是另一项未完成差异。未涉及公网线路。


### 2026-11-22 订阅快照更新保留用户出口引用

健康检查组从订阅来源导入新快照时，会替换该来源在组内的节点。旧快照节点若仍被用户级转发目标或当前健康检查组的固定备用连接器引用，现在会与规则、其他健康检查组和连接器链路一样保留在核心连接器列表中，避免保存后用户出口指向不存在的连接器。新增 DOM 回归：更新来源快照时，仍被用户路由引用的旧节点与仍作为组外固定备用连接器的旧节点分别保留，新快照节点加入组内且两项引用不变。

定向验收通过：`pnpm --dir web exec vitest run src/server-policy-editor.dom.test.tsx --maxWorkers=1 -t 'imports only an accepted account-owned subscription snapshot'`。


### 2026-11-22 Xray VLESS 路由号范围交集

服务端 Xray 策略中的多个 `vless-route` 条件若出现在 AND 下，现在按 0–65535 的数值范围求精确交集，支持逗号分隔的离散值及闭区间；重叠和相邻结果归并，空交集不产生匹配规则。sing-box 仍明确拒绝 Xray 专属条件。API 保存、重读与部署预检保留嵌套范围条件；渲染回归验证 `14-20,100-200` 与 `18-24,150-250` 输出 `18-20,150-200`；固定 Xray 26.10.31 和 26.3.27 的真实 VLESS 代理请求验证路由号 14/21 被拒、18/20 被放行，目标只收到两次请求。

定向验收通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestXrayVLESSRoutePolicySurvivesDeploymentReview$' -count=1`；`scripts/go.sh test -p=1 ./internal/render -run '^TestServerPolicyMatchesVLESSRouteOnlyOnXray$' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeXrayServerRoutesByVLESSRouteNumber$' -count=1 -v`。


### 2026-11-22 Xray 直接出站域名解析策略

Xray 监听的「直接出站」设置现在可选择目标域名解析策略：系统默认、AsIs、Use/Force 系列及 IPv4/IPv6 优先级。策略保存在监听级 `xrayFreedom`，编译到对应 Freedom 出站的 `streamSettings.sockopt.domainStrategy`，并同时作用于规则指定的直连出站；由连接器转发的流量不受影响。sing-box 和不支持该选项的核心版本不会显示此设置，领域校验也拒绝未知值。路径编辑器在移除服务器前会识别该监听级设置，避免静默丢弃。

定向领域校验、renderer、部署 API 保存/重读/预检、路由编辑 DOM 用例通过，Web TypeScript 检查通过。固定 Xray 26.10.31 和 26.3.27 原生配置检查通过；26.10.31 另以本地双栈隔离源站和可控 DNS fixture 实测 `UseIPv4`/`UseIPv6`，返回内容及 DNS 查询类型均符合所选地址族。该结果覆盖选定固定版本和本地 fixture，不外推到任意系统解析器或远端网络。命令：`scripts/go.sh test -p=1 ./internal/domain ./internal/render -run 'TestXrayFreedom(DomainStrategyRendersAsOutboundSocketOption|OptionsAreBoundedAndRequireAnEffect|OptionsRenderOnlyOnDirectOutbound|OptionsRemainListenerScopedOnOneCore)$|TestNativeXrayFreedomOptionsConfiguration' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeXrayFreedomDomainStrategyUsesSelectedAddressFamily$' -count=1 -v`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_XRAY_BIN="$PWD/bin/stock-cores/xray-26.3.27-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeXrayFreedomOptionsConfiguration$' -count=1 -v`；`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestXrayFreedomDomainStrategyPersistsAndPassesDeploymentReview$' -count=1`；`pnpm --dir web exec vitest run src/server-destination-policy.dom.test.tsx -t 'Xray direct outbound domain resolution strategy' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`。依据：[Xray Freedom](https://github.com/XTLS/Xray-docs-next/blob/main/docs/en/config/outbounds/freedom.md) 与 [Xray Sockopt](https://github.com/XTLS/Xray-docs-next/blob/main/docs/en/config/transports/sockopt.md)。


### 2026-11-22 订阅客户端自动识别补充

补充常用客户端 User-Agent 交付：FlClash 获取 Mihomo 格式；Nekoray 与 Streisand 获取 Base64 分享链接，匹配限定为完整产品名/版本前缀，避免相似名称误判。v2rayN/v2rayNG 和现有 Clash.Meta、Stash、HiddifyNext、NekoBox、Happ 识别保持原行为。订阅交付回归覆盖格式选择、主体内容和 `Vary: User-Agent`。

定向验收：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionTemplateDeliveryAndRevocation$' -count=1`。参考：[s-ui Subscription Service](https://github.com/alireza0/s-ui/wiki/Subscription-Service)（列出 v2rayN、v2rayNG、Nekoray、Streisand 的分享链接格式，以及 Mihomo/Clash、FlClash 的兼容格式）。


### 2026-11-22 Xray 自动组端点标签前缀冲突

Xray 自动组以出站标签前缀选择成员。原有 `node-{endpointID}` 在 ID 存在前缀关系时可能把组外节点一起选入，因此此前拒绝配置。现在只对发生前缀冲突的端点使用由稳定 ID 计算的固定长度散列标签；普通端点标签保持原样。渲染回归逐一核对两个自动组实际选择的端点集合，确认共享节点保留、组外相似 ID 不会误入；固定 Xray 26.10.31 与 26.3.27 原生配置检查通过。

定向验收：`scripts/go.sh test -p=1 ./internal/render -run '^(TestXrayFullConfigKeepsPrefixRelatedEndpointIDsOutOfEachOthersBalancers|TestXrayClientGroupsRejectUnrepresentableSemantics)$' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeXrayFullClientPrefixRelatedIDsConfiguration$' -count=1 -v`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_XRAY_BIN="$PWD/bin/stock-cores/xray-26.3.27-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeXrayFullClientPrefixRelatedIDsConfiguration$' -count=1 -v`。


### 2026-11-22 sing-box 官方客户端订阅识别

自动识别 sing-box 官方 Android/iOS/macOS/tvOS 客户端的 `SFA/<版本>`、`SFI/<版本>`、`SFM/<版本>`、`SFT/<版本>` User-Agent，以及官方桌面端 `SFL (sing-box <核心版本>; …)`、`SFW (sing-box <核心版本>; …)` 格式，交付已发布的 sing-box 配置。匹配按完整产品名及数字版本判断；`NotSFI`、`SFIX` 等近似名称不会命中。定向 HTTP 回归核对主体响应和 `Vary: User-Agent`。

定向验收：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionTemplateDeliveryAndRevocation$' -count=1`。参考：[sing-box Apple clients](https://sing-box.sagernet.org/clients/apple/)、[sing-box desktop User-Agent source](https://github.com/SagerNet/sing-box-for-desktop/blob/main/src/main/userAgent.ts)。

### 2026-11-22 服务端监听拒绝固定用户凭据

服务端监听的 UUID、用户名和登录密码必须由用户账户的 principal 凭据提供，不再允许把单个账号凭据留在监听连接参数中。共享端点密钥仍按现有协议模型保留，但不能代替每用户凭据。领域发布校验和 renderer 回归分别验证固定 VLESS UUID、Trojan 密码及 SOCKS 用户名/密码均会明确拒绝；监听库存 API 创建也会拒绝并且不落库。服务端表单不再显示共享用户凭据输入，用户凭据说明指向按用户设置的入口配置。VLESS 规则保存/重读/发布检查回归已改用按用户 UUID 凭据，并显式匹配授权主体。部署保存现会在解析/规范化平台证书前拒绝监听级账号凭据，避免旧值被清洗后以带诊断的成功响应保存；库存校验共用相同的凭据归属规则。恢复旧部署记录的 API 回归确认旧字段保留可见、保存返回 422，原记录不变。测试夹具也移除了绕过账户授权 API 的合成 principal，改为用真实账号授权身份验证多监听回退和分流。HTTP API 整包尚未重跑；不以本轮定向通过推断整包通过。

定向验收：`scripts/go.sh test -p=1 ./internal/domain ./internal/render -run '^(TestServerListenerRejectsCredentialsStoredOnEndpoint|TestServerRendererRejectsFixedEndpointCredentials)$' -count=1`；`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestXrayVLESSRoutePolicySurvivesDeploymentReview$' -count=1`；`pnpm --dir web exec vitest run src/connection-fields.dom.test.tsx -t 'presents principal authentication|does not expose a fixed UUID' --maxWorkers=1`。

定向验收通过：`scripts/go.sh test -p=1 ./internal/domain ./internal/httpapi -run '^(TestServerListenerRejectsCredentialsStoredOnEndpoint|TestListenerCredentialOwnershipRejectsCredentialsEvenWithPrincipalMode|TestListenerInventoryRejectsFixedUserCredentials|TestLegacyServerDraftRejectsListenerFixedCredentialsOnSave)$' -count=1`；`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestServerPublicationMultipleListenersOneInstance|TestFleetPreviewIncludesRoutesOfRemovedListener|TestXrayVLESSRoutePolicySurvivesDeploymentReview)$' -count=1`；`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestFleetRollbackRefreshesCredentialsAndDoesNotResurrectRevokedGrants$' -count=1`。旧 API fixture 清理和 HTTP API 整包验收仍需继续。

### 私有订阅与套餐状态边界

不依赖平台入口凭据的私有配置交付，不消耗也不继承套餐额度、过期或暂停状态；账号仍须存在且启用，并且授权开始时间/周期锚点已到。含平台凭据的输出仍要求套餐有效，平台账号禁用时两类输出均拒绝。`TestPrivateExternalFeedDoesNotConsumePlatformServiceEligibility`、`TestPrivateSubscriptionOutputHonorsFutureCycleAnchor` 与 `TestOutputRotationRecoveryDoesNotMisclassifyRevocationOrPlatformSuspension` 定向通过。


### 2026-11-22 Xray 客户端正则域名交集失败关闭

修复 Xray 完整客户端规则的正则与域名条件 AND 交集：Xray 的正则匹配和普通域名列表无法在当前规则模型中无损相交，renderer 现在返回 `XRAY_RULE_COMBINATION_UNSUPPORTED`，不再把该规则编译为空分支而让流量落到默认去向。固定版本能力回归同步当前 Xray/sing-box 服务端已声明协议清单；多监听 renderer 测试改用按用户签发的有效 SOCKS 凭据，验证不同监听的路由仍隔离。renderer 包全量定向回归通过。

验收：`scripts/go.sh test -p=1 ./internal/render -run '^TestClientDomainRegexRoutingIsRenderedOnlyWhereRepresentable$' -count=1`；`scripts/go.sh test -p=1 ./internal/render -run '^TestStockSecurityVersionsPreserveHistoricalAndIndependentTargets$' -count=1`；`scripts/go.sh test -p=1 ./internal/render -run '^(TestStockXrayMultipleListenersKeepIndependentRoutes|TestStockSingBoxMultipleListenersKeepIndependentRoutes|TestStockXrayMultipleListenersReusePortAcrossNetworks)$' -count=1`；`scripts/go.sh test -p=1 ./internal/render -count=1`。

### 2026-11-22 认证中转逐用户凭据

发布线路现在会在每个要求 principal 认证的中转监听分别签发该用户的凭据，并为前一跳生成该用户专属连接器。中间 principal 的下一跳动作也绑定到自己的连接器；终点 principal 保持直连。没有共享模板时，新用户可从已有用户的连接参数派生，但先清除旧账号认证字段再写入新凭据。换证会按旧凭据身份清理，不会误删同 ID 的新连接器或新 principal。默认动作引用的无凭据模板在首次签发后转为拒绝。刷新配置只保留仍有有效授权的各跳记录；用户读取接口不返回中转凭据。诊断路径在所有账号使用隔离连接器时选择已应用连接器作为路径标识，不返回凭据。

三监听、每跳均启用 principal 的配置级验收覆盖逐跳独立凭据、中间跳路由动作、终点直连、凭据篡改拒绝及换证后新旧记录隔离。两监听 HTTP API 与 Xray/sing-box 发布回归也通过。另有 Xray 26.10.31 三个本地 Agent 核心的真实流量验收：入口 VLESS 请求经两个分别认证的中转监听抵达本机回显服务；移除三处用户 principal 并重新应用后，原入口凭据无法继续转发。新增 `TestPublishedThreeHopPrincipalAPIReissuesEveryTransitCredential` 验证三跳 API 签发、grant 持久化、同一入口换证，以及 entry/middle/exit 的新 principal、逐跳连接器凭据和中间/终端动作均与新 grant 一致。该 API 用例与三 Agent 数据面用例分别通过；尚未由单一端到端测试把 API 签发直接驱动到三个 Agent 的运行态应用。

定向验收通过：`scripts/go.sh test -p=1 ./internal/domain -run '^TestConnectionWithPrincipalCredentialProjectsPerUserDialSettings$' -count=1`；`scripts/go.sh test -p=1 ./internal/store -run '^(TestManagedDiagnosticPinsEveryAppliedHopAndRejectsUnknownOrAmbiguousPath|TestManagedDiagnosticSelectsAnAppliedPerUserTransitConnector)$' -count=1`；`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestProvisionTransitBindingIssuesPerSubjectCredentialsAndRevokesBinding|TestProvisionTransitBindingPreservesSharedShadowsocks2022EndpointKey|TestProvisionPublishedTransitBindsEveryAuthenticatedHop|TestPublishedRoutePrincipalsRequireExactAppliedManifest|TestPublishedSingBoxPrincipalsRequireExactAppliedManifest|TestPublishedSingBoxTrojanUsesIndependentPasswords|TestPublishedThreeHopPrincipalAPIReissuesEveryTransitCredential)$' -count=1`；`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/integration -run '^TestNativeThreeHopXrayTransitUsesPerHopCredentials$' -count=1 -v`。此次初次把较大回归组合运行时遇到一次 SQLite WAL context deadline；拆分后的定向组合通过。完整 HTTP API 包及全量门禁尚未运行。

### 2026-11-23 核心域名 DNS 分流

核心实例可配置最多 64 条域名 DNS 分流规则，匹配完整域名、后缀或关键字，并为每条规则指定受支持的 DNS 上游传输。普通 Xray 与 sing-box 的库存 API 保存/读取并拒绝非法更新；核心编辑器提供对应规则表单。Xray 内置 DNS 查询现在通过具名路由出站，避免多监听的默认拒绝规则吞掉 resolver 请求；sing-box 多监听配置沿用核心 DNS 策略一次，避免重复 server tag。固定 Xray 26.10.31/26.3.27 与 sing-box 1.14.3/1.14.4 使用双上游本地 DNS fixture 查询：匹配规则的请求到达指定上游并返回其记录，未访问默认备用上游。Xray 对命中规则关闭 fallback，避免失败或答案不符时向其他 resolver 回退。领域/render、API 保存读取、单项 DOM 和 TypeScript 检查通过。该项只覆盖精确域名/后缀/关键字策略；更广的 DNS 规则与资源、核心导入编辑等路由/订阅差异仍按矩阵继续验收。

定向命令：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_XRAY_BIN="$PWD/bin/stock-cores/xray-26.3.27-linux-amd64" ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/stock-cores/sing-box-1.14.3-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^(TestServerDNSDomainRoutes|TestNativeCoreDNSDomainRouteQueriesSelectedUpstream)$' -count=1`；`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestCoreDNSRoutesPersistAndRejectInvalidUpdates$' -count=1`；`pnpm --dir web exec vitest run src/server-onboarding.dom.test.tsx -t 'domain-specific DNS upstream' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`。

### 2026-11-23 订阅来源按账号隔离

服务器健康组记录订阅来源时，现在同时保存来源所有者 ID 与来源 ID。导入相同来源 ID 时只替换同一所有者的快照与连接器；其他账号的来源记录和节点保持不变。来源身份参与导入连接器的稳定 ID 生成。服务端 renderer 也按所有者与来源 ID 组合校验唯一性，允许不同账号的同名来源进入同一健康组，同时拒绝同账号重复引用。旧版缺少所有者 ID 的来源引用不会被猜测匹配或覆盖。

验证：`pnpm --dir web exec vitest run src/server-policy-editor.dom.test.tsx -t 'replaces an accepted source snapshot|same-ID subscription sources' --maxWorkers=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestServerBalancerSourcesPersistOwnerScopedIdentityThroughAPI$' -count=1`、`scripts/go.sh test -p=1 ./internal/render -run '^TestServerBalancerSourceIdentityIsOwnerScoped$' -count=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。已验证同名来源跨账号可在 UI 导入、API 保存/读取保留两条不同 owner 的来源记录，且 renderer 接受合法组合并拒绝同 owner 重复身份。完整 HTTP API 包与全量门禁未运行。


### 2026-11-23 授权开始时间早于周期锚点

个人授权接口此前会在修改授权开始时间或周期定义时无条件把周期锚点重置为开始时间，无法表达用户选定的情形：授权开始时间早于周期锚点，锚点前不提供服务，锚点时才开始。现在仅当请求未显式提交新锚点时沿用既有的自动锚定规则；显式锚点会被保留。周期变更仍由 `PutEntitlement` 的事务历史保护拒绝回写已有用量。

验收：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestEntitlementAPIHonorsExplicitCycleAnchorLaterThanStart$' -count=1`；`ROUTEWEAVER_CORE_BIN_DIR="$PWD/bin/cores" ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativePublishedStockXrayAutomaticAuthorizationSync$' -count=1`；`ROUTEWEAVER_CORE_BIN_DIR="$PWD/bin/cores" ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" ROUTEWEAVER_NATIVE_PROCESS_TESTS=sing-box scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativePublishedStockSingBoxAutomaticAuthorizationSync$' -count=1`。API 用例覆盖锚点前零额度、锚点时额度开始及存在用量后拒绝移动锚点；两个核心的本地 Agent 原生流程覆盖锚点前 Alice 不能连接、Bob 仍可用，以及锚点到达后自动下发、应用并恢复 Alice 授权。完整门禁未运行。


### 2026-11-23 健康组来源快照更新

当已导入的订阅来源出现新快照时，服务器策略编辑器会在对应来源行显示“更新快照”操作。操作需确认，更新只写入部署草稿；管理员仍需保存并发布才会影响核心运行配置。旧节点在被其他规则/账号/备用出口引用时继续保留，防止替换来源节点时破坏现有路由引用。

验收：`pnpm --dir web exec vitest run src/server-policy-editor.dom.test.tsx -t 'replaces an accepted source snapshot' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。DOM 回归验证更新按钮、确认文案、凭据投影、受引用旧节点保留及新快照草稿保存。


### 2026-11-23 周期锚点的授权预览与应用

补充验证实际管理授权工作流：周期起点晚于授权开始时间时，预览保留明确输入的锚点，确认应用后仍保留该锚点；锚点前授权状态为未开始且额度/线路为空，锚点时授权和额度生效。已有历史时，授权策略预览会阻止移动周期起点。

定向验收：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestPolicyEditPreviewAndApplyPreserveLaterCycleAnchor|TestEntitlementAPIHonorsExplicitCycleAnchorLaterThanStart|TestEntitlementCycleEditWithUsageHistoryReturnsReviewBlocker)$' -count=1`。


### 2026-11-23 健康组订阅导入提示

健康组导入/更新订阅快照时，确认框按协议显示将跳过的节点数量，完成状态也列出跳过协议。凭据仍通过现有当前账号快照接口读取；更新只修改服务器部署草稿，保存并发布后才影响核心。此修复让导入结果更明确，不代表矩阵中的动态订阅节点池已实现；该能力仍需单独设计并验收，不能让来源轮询直接静默更改已发布路由。

定向验收：`pnpm --dir web exec vitest run src/server-policy-editor.dom.test.tsx -t 'keeps same-ID subscription sources separate when their owners differ' --maxWorkers=1`；`pnpm --dir web exec tsc --noEmit --pretty false`。


### 2026-11-23 健康组跟进已接受的订阅快照

已导入的健康组来源现在可显式启用“自动跟进已接受的更新”。自动或人工接受来源新快照时，控制面在同一事务内更新匹配的已保存部署草稿；不会发布配置或触发 Agent。打开的编辑器仍会同步本地草稿视图，关闭编辑器不影响后台更新。来源禁用、其他账号引用及未启用跟进的引用保持不变；可能破坏健康组约束的来源更新会失败并保留旧快照、草稿及应用历史。关闭跟进后不再自动更新。

定向验收：`pnpm --dir web exec vitest run src/server-policy-editor.dom.test.tsx -t 'replaces an accepted source snapshot|follows an accepted source snapshot' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestSourceAcceptanceUpdatesOnlyOptedInServerDrafts|TestManualSourceCandidateAcceptanceUpdatesFollowedServerDraft|TestAutomaticSourceRefreshKeepsAcceptedSnapshotWhenFollowedGroupWouldBecomeInvalid)$' -count=1`。2026-11-23 静态门禁通过；全量门禁未运行。


### 2026-11-23 健康组按条件动态跟进来源节点

健康检查组的订阅来源现在可保存协议、地区、名称正则和标签筛选。导入当前快照及自动跟进后续已接受快照时，均使用同一筛选条件重算成员；筛选后无可用节点或结果会破坏组约束时，更新失败并保留原草稿。快照接受只更新已启用跟进的部署草稿，不发布、不触发 Agent；管理员仍通过原有检查和发布流程应用。来源与节点仍按账号隔离。

定向验收：`pnpm --dir web exec vitest run src/server-policy-editor.dom.test.tsx -t 'replaces an accepted source snapshot|follows an accepted source snapshot|keeps same-ID subscription sources separate' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestSourceAcceptanceUpdatesOnlyOptedInServerDrafts|TestServerBalancerSourcesPersistOwnerScopedIdentityThroughAPI)$' -count=1`、`scripts/go.sh test -p=1 ./internal/render -run '^TestServerBalancerSourceIdentityIsOwnerScoped$' -count=1`。覆盖区域筛选、跳过不支持协议、来源账号隔离、API 持久化、渲染校验及自动接受后的草稿跟进。完整 API 包和全量门禁未运行。


### 2026-11-23 用户个人限制批量编辑

批量编辑用户现在可为 2–100 个已有个人授权的账号设置在线 IP 数、并发连接数或入口限速。限速界面使用 Mbps，按十进制精确换算为 API/账本使用的字节/秒；数值 `0` 表示不限速/不限制，不提交数值则清除个人覆盖并继承各自当前服务方案/用户组策略。更新、策略校验和逐用户审计在一个事务内完成，缺少授权、无效账号或不合法数值时整批失败；其他授权字段保持不变。有效策略读取已验证显式 `0`、精确限速值与继承方案值的不同结果。管理 OpenAPI 已描述限速的字节/秒单位。

定向验收：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestBatchUserLimitOverrides|TestAdminOperationsOpenAPI)$' -count=1`、`pnpm --dir web exec vitest run src/users-inventory-read-recovery.dom.test.tsx -t 'sets an individual account limit' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。以上均通过；完整 HTTP API 包和全量门禁未运行。

### 2026-11-23 渲染回归夹具使用用户凭据

域名/传输拒绝测试的两个旧夹具把 VMess UUID 和协议凭据直接放在监听上，因此在当前“监听不保存固定用户凭据”的领域规则下提前失败，未到达它们原本要验证的 VMess 安全字段及 WebSocket/HTTPUpgrade 请求头拒绝断言。测试现改用 `principals` 认证主体承载 UUID/密码，保留原有拒绝断言，不放宽生产校验。

验收：`scripts/go.sh test -p=1 ./internal/domain ./internal/render ./internal/importer -count=1` 全部通过。


### 2026-11-23 OpenVPN 客户端路由前缀导入/导出

`.ovpn` 的 `route` IPv4 网络/掩码与 `route-ipv6` 现在归一化为 sing-box 客户端端点可表达的 IPv4/IPv6 前缀；`.ovpn` 导出按地址族还原为对应指令。路由带单项 gateway/metric 时明确拒绝，因为当前 sing-box endpoint 只支持路由前缀及统一的 `route_gateway` / `route_metric`，无法无损表达逐条覆盖。其他不能映射的路由形式不会静默丢弃。

定向验收：`scripts/go.sh test -p=1 ./internal/importer -run '^TestOpenVPN' -count=1`、`scripts/go.sh test -p=1 ./internal/render -run '^TestOpenVPN' -count=1`。覆盖 IPv4/IPv6 规范化、单项 gateway/metric 拒绝，以及 sing-box JSON → `.ovpn` → OpenVPN 导入的路由往返。`git diff --check` 当前被既有未触碰文件 `internal/store/effective_policy.go:509` 的 EOF 空行问题阻断；本轮未改该文件。完整 HTTP API 包与全量门禁未运行。


### 2026-11-23 OpenVPN 客户端路由与计时参数往返

在路由前缀基础上，`.ovpn` 导入/导出现在还保留 `ping`、`ping-restart`、`reneg-sec`、`reneg-bytes`、`reneg-pkts`、`tls-timeout`、`hand-window` 与 `explicit-exit-notify`。秒数在领域模型中归一为 whole-second duration；`ping-restart 0` 和 `reneg-sec 0` 映射为显式禁用。之前已记录的逐条路由 gateway/metric 仍明确拒绝；完整 OpenVPN 矩阵还有其他未核对/不支持项，本次不将整体标记完成。

验收：`scripts/go.sh test -p=1 ./internal/importer -run '^TestOpenVPN' -count=1` 与 `ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestOpenVPN' -count=1` 均通过；sing-box 1.14.4 原生 `check` 覆盖导出的路由前缀与计时参数。测试还验证 `vpn_gateway` 被拒绝及 profile JSON→`.ovpn`→导入往返。总门禁未运行。


### 2026-11-23 OpenVPN 交互认证 profile 往返

`.ovpn` 导入与导出现在保留 `auth-retry` 与 `static-challenge` 文本/回显设置，静态挑战以安全的 quoted argument 写出；导入校验挑战格式、回显值和认证重试枚举。领域渲染拒绝将这些 TLS/账号认证设置用于 static-key 模式，且要求静态挑战与账号凭据成组。

验收：`scripts/go.sh test -p=1 ./internal/importer -run '^TestOpenVPN' -count=1` 与 `ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestOpenVPN' -count=1` 通过；固定 sing-box 1.14.4 原生 `check` 覆盖导出的认证和此前路由/计时设置。完整 API 包及总门禁仍未运行。


### 2026-11-23 OpenVPN data-channel profile 往返

`.ovpn` 导入/导出新增 `data-ciphers-fallback`、UDP `fragment`、`replay-window`、`compress`、`comp-lzo` 和 `allow-compression`。不支持的 `fragment ... mtu` 变体会拒绝导入。renderer 对分片传输、重放窗口范围及压缩枚举执行领域校验，避免把无效字段交给核心或静默清洗。

定向验收：`scripts/go.sh test -p=1 ./internal/importer -run '^TestOpenVPN' -count=1` 与 `ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestOpenVPN' -count=1` 通过；后者对实际导出的 sing-box 1.14.4 配置执行原生 `check`，覆盖上述字段与此前的路由、认证及计时往返。外部 OpenVPN GUI 客户端尚未在本机验收。


### 2026-11-23 OpenVPN CLI profile 语法验收

本地没有系统安装的 OpenVPN。通过 `nix run nixpkgs#openvpn -- --version` 临时取得 OpenVPN 2.6.23，并为 OpenVPN profile 往返测试增加可选的 CLI 解析步骤。设置 `ROUTEWEAVER_OPENVPN_BIN` 后，测试将实际导出的 `.ovpn` 交给 `openvpn --config <file> --show-ciphers` 解析；本次命令通过。该证据仅覆盖客户端文件语法，不代表与服务端握手或隧道流量。

验收：`ROUTEWEAVER_OPENVPN_BIN=/nix/store/5mrcmjl5m7jqbwq3qw64a03whq84yxmq-openvpn-2.6.23/bin/openvpn scripts/go.sh test -p=1 ./internal/render -run '^TestOpenVPNClientProfileRendersEndpointAndPushedDNS$' -count=1`。


### 2026-11-23 通用连接器 Linux 路由标记

普通直连 SOCKS/HTTP/VLESS/VMess/Trojan 连接器现在可设置 Linux 路由标记。Xray 输出 `streamSettings.sockopt.mark`，sing-box 输出 `routing_mark`。链式拨号及 WireGuard、OpenVPN、Tailscale、OpenConnect、Cloudflared 协议专属拨号器拒绝通用字段；UI 提示仅 Linux 有效。

验收：`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^Test(Native)?ServerConnectorRoutingMark$' -count=1` 通过，覆盖渲染拒绝、Xray 26.10.31 原生配置和 sing-box 1.14.4 原生 `check`；前端 `server-connector-connection.dom.test.tsx` 保存用例与 `pnpm --dir web exec tsc --noEmit --pretty false` 已通过。未验证 Agent 主机能力、CAP_NET_ADMIN 或实际内核策略路由效果。总门禁未运行。


### 2026-11-23 Shadowrocket 订阅快捷导入

节点订阅页新增 Shadowrocket、v2rayNG 与 sing-box 快捷导入链接。Shadowrocket 按 `shadowrocket://add/sub://{base64(订阅完整 URL)}?remark={URL 编码名称}` 生成，保留标准 Base64 的 `+`、`/` 和 padding；v2rayNG 按 `v2rayng://install-sub?url={URL 编码订阅完整 URL}&name={URL 编码名称}` 生成；sing-box 使用 `sing-box://import-remote-profile?url={URL 编码 sing-box 配置地址}#{URL 编码名称}`，目标本身为 sing-box 时链接指向默认订阅，否则指向已生成的 sing-box 替代配置。仅节点订阅且确有分享链接时显示；完整配置、素材包不显示。格式依据 [3x-ui Shadowrocket 导入格式修复记录](https://github.com/MHSanaei/3x-ui/issues/3945)、[3x-ui 标准 Base64 修复](https://github.com/MHSanaei/3x-ui/issues/5001)、[v2rayNG 官方 URI 注册](https://github.com/2dust/v2rayNG/blob/master/V2rayNG/app/src/main/AndroidManifest.xml) 与 [sing-box 客户端 URL scheme](https://github.com/SagerNet/sing-box/blob/testing/docs/clients/general.md)。

验收：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscription(PageBuildsShadowrocketImportLink|TemplateDeliveryAndRevocation)$' -count=1` 通过。覆盖自定义 query 模板、中文/特殊字符名称、HTML 属性编码及非节点配置不暴露导入入口。未在独立 Shadowrocket、v2rayNG 或 sing-box 客户端中运行验收；模块总门禁未运行。

### 2026-11-23 服务端健康组订阅来源复核

线路健康组可将订阅已接收快照中的节点作为普通组成员，和手动添加的连接器一起参加核心探测；来源快照及成员映射保存在部署草稿。选择自动跟进后，后台接受的新快照会在同一存储事务内同步到匹配的已保存部署草稿；自动接受和人工接受均覆盖，未启用跟进及其他账号的来源引用保持不变。同步只改草稿，不发布、不触发 Agent；仍需人工检查并发布才改变核心配置，也不是核心直接拉取订阅。API 回归验证凭据更新、保留手动节点、草稿状态、未跟进与跨账号隔离，人工接受路径也已覆盖。此前“只同步打开编辑器”的限制已移除。

失败关闭回归还覆盖自动接受会让健康组少于两个节点的快照：更新返回 422，旧快照、草稿和应用历史均保持不变。该用例同时修复此前失败路径仍追加应用历史的问题。定向命令：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestAutomaticSourceRefreshKeepsAcceptedSnapshotWhenFollowedGroupWouldBecomeInvalid$' -count=1`。

### 2026-11-23 sing-box 连接器本地绑定选项

服务器连接器可设置 `bind_address_no_port` 与 `reuse_addr`。选项只在普通 sing-box 直连 SOCKS/HTTP 等受支持的拨号配置中呈现；`bind_address_no_port` 还要求填写来源 IP，并注明 Linux 限制。Xray、链式拨号及使用专用协议拨号器的连接器会明确拒绝这两个通用字段，避免表单/API 接受后静默忽略。部署 API 保存/读取、DOM 提交、渲染约束、sing-box 1.14.3/1.14.4 固定二进制 `check` 与前端类型检查均通过。定向命令：`pnpm --dir web exec vitest run src/server-connector-connection.dom.test.tsx -t 'saves sing-box local bind reuse options only for a direct connector' --maxWorkers=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestServerConnectorLocalBindOptionsPersistThroughAPI$' -count=1`、`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^(TestServerConnectorLocalBindReuseOptions|TestNativeSingBoxServerConnectorLocalBindOptions)$' -count=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。原生 `check` 只验证固定版本接受配置；未证明 Agent 主机权限、Linux 内核端口分配行为或 `SO_REUSEADDR` 的实际网络效果。

### 2026-11-23 sing-box 连接器网络命名空间

普通 sing-box 直连连接器新增 Linux `netns` 名称/路径设置，表单与 API 往返保留该值，渲染为共享拨号字段。Xray、链式拨号及 WireGuard、OpenVPN、Tailscale、OpenConnect、Cloudflared 专用 endpoint 明确拒绝。渲染校验限制长度并拒绝空白包装、换行和空字符。依据 [sing-box 官方 Dial Fields 文档](https://sing-box.sagernet.org/configuration/shared/dial/)；1.14.3/1.14.4 原生 `check`、连接器 API 往返、单项 DOM 和 TypeScript 检查通过。`check` 不证明目标 Linux 网络命名空间存在，也不证明 Agent 有权进入该命名空间；实际隔离流量尚未验收。命令：`pnpm --dir web exec vitest run src/server-connector-connection.dom.test.tsx -t 'saves sing-box network namespace on a direct connector' --maxWorkers=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestServerConnectorLocalBindOptionsPersistThroughAPI$' -count=1`、`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^(TestServerConnectorLocalBindReuseOptions|TestNativeSingBoxServerConnectorLocalBindOptions)$' -count=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。

### 2026-11-23 订阅节点身份消歧

订阅刷新遇到同一连接位置的多节点同时更换凭据时，不再把解析失败报错，也不猜测身份对应关系。导入器返回带临时 ID 的候选和旧/新节点选项；自动模式将其转为待审核候选。审核界面要求逐个选择“对应原节点”或“作为新节点”，接受 API 校验候选映射和旧节点引用后复用用户选定的稳定 ID；未配对的旧节点作为移除项，未配对的新节点保留新 ID。系统按最终映射重算变更与依赖影响。拒绝或无效映射不会改变已接受快照。候选摘要不返回连接凭据；凭据仍只存在来源加密记录中的候选快照。

定向验收：`scripts/go.sh test -p=1 ./internal/httpapi ./internal/importer -run 'TestAutomaticSourceUpdateRequiresExplicitIdentityResolution|TestAmbiguousBulkCredentialChangesKeepPreviousSnapshot' -count=1`、`pnpm --dir web exec vitest run src/source-refresh.dom.test.tsx -t 'explicit old-to-new identity choices'`、`pnpm --dir web run typecheck`。测试覆盖自动刷新挂起、凭据不泄露、重复映射被拒后仍可正确接受、API 保留用户选择的旧 ID，以及审核 UI 必须完成并提交映射。完整门禁尚未运行。

### 2026-11-23 Shadowrocket Shadowsocks 2022 订阅兼容

订阅发布现在同时冻结标准 SIP022 链接和 Shadowrocket 专用链接。Shadowrocket/版本 User-Agent 仅在有可导出的纯节点链接时选择其 Base64 变体；其中 Shadowsocks 2022 的方法与用户密钥使用 URL-safe Base64 userinfo，其他客户端仍获得原 SIP022 形式。自定义客户端匹配优先级不变；显式 format=base64 仍返回标准格式。来源往返与完整发布、令牌下载 HTTP 回归通过。依据 3x-ui 对 Shadowrocket `User-Agent` 路由和 SIP022 Shadowsocks 2022 编码问题的公开记录（https://github.com/MHSanaei/3x-ui/issues/7146）。定向验收：`scripts/go.sh test -p=1 ./internal/render -run '^TestShadowrocketShareLinksUseCompatibleShadowsocks2022Userinfo$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestOutputShareLinksFreezeReviewedNodesAndRespectRotation/shadowsocks$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionTemplateDeliveryAndRevocation$' -count=1`。未运行独立 Shadowrocket 客户端；目标客户端导入行为仍需真机验收。

### 2026-11-23 分享链接无损边界复核

复核客户端分享链接投影：VLESS、VMess、Trojan、Shadowsocks、SOCKS、HTTP(S)、Hysteria、Hysteria2、TUIC、AnyTLS 与 NaiveProxy 都先构建可表达字段投影，再与完整连接对象比对；链接格式无法保留任一已配置字段时返回空结果，由整组输出逻辑拒绝交付，避免静默丢失凭据、TLS 或传输参数。定向验收通过：`scripts/go.sh test -p=1 ./internal/render -run '^(TestClientShareLinksRefuseLossyOptionsAcrossEntireList|TestVMessShareLinksPreserveTransportAndTLS|TestModernShareLinksPreserveAuthenticationAndTLS|TestShadowrocketShareLinksUseCompatibleShadowsocks2022Userinfo|TestNaiveShareLinksRefuseUnrepresentableOptions|TestHTTPShareLinksPreserveAuthenticationAndOptionalTLS|TestVlessAndTrojanShareLinksPreserveXrayTransportFields|TestShareLinksPreserveWebSocketEarlyData|TestVLESSShareLinksPreserveFallbackRuleClientParameters)$' -count=1`。这仅关闭当前实现的投影/拒绝逻辑回归；独立客户端实际导入兼容性仍须按客户端分别验收。

### 2026-11-23 sing-box 原生导入 endpoint 支持与遗漏提示

sing-box 来源导入现将 `openvpn-client` 和 `wireguard` endpoint 提取为客户端连接选项。WireGuard 保留接口、peer、路由与密钥字段；连接身份使用首个 peer 的服务器地址和端口，不以可变显示名作为身份。API 的来源快照按现有凭据边界保存私钥和 peer 预共享密钥：普通响应及其他账户不可见，所有者可显式 reveal。变更摘要只报告字段变化，不返回密钥值。其他尚不支持的 endpoint 仍返回带原始序号的 `non-connection-endpoint` 诊断，不静默跳过，也不包含配置原文或凭据。

定向验收通过：`scripts/go.sh test -p=1 ./internal/importer ./internal/domain ./internal/render ./internal/httpapi -run 'TestParseSingBoxImportsWireGuardEndpointAsClientNode|TestSingBoxClientProfileRendersImportedWireGuardEndpoint|TestWireGuardRouteSubscriptionContainsOnlyPublicEntry|TestWireGuardKeyRedaction|TestSingBoxWireGuardEndpointSourceImportIsPrivateAndRevealable' -count=1`、固定 sing-box 1.14.3/1.14.4 原生配置检查、`pnpm --dir web exec tsc --noEmit --pretty false`。此前 endpoint 遗漏诊断的 importer 与审核页定向回归仍覆盖序号和不泄露密钥。该路径是节点连接提取，不是完整 sing-box 配置迁移或 endpoint 全字段双向重导出；其他 endpoint 类型仍不支持。Agent 上真实 WireGuard 流量不在本次验收中。

### 2026-11-23 核心 DNS 正则分流

核心 DNS 分流现支持完整域名、后缀、关键字和 RE2 正则匹配。Xray 输出 `regexp:` DNS server 选择器；sing-box 输出 `domain_regex` DNS 规则。重复表达式、非法正则和缺少上游均在渲染/保存边界拒绝。库存表单可选“域名正则”，保存时保留原表达式。

定向检查通过：`scripts/go.sh test -p=1 ./internal/render -run '^(TestServerDNSRegexRoutesRenderForXrayAndSingBox|TestServerDNSDomainRoutesRejectUnsupportedAndAmbiguousRules)$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestCoreDNSRoutesPersistAndRejectInvalidUpdates$' -count=1`、`pnpm --dir web exec vitest run src/server-onboarding.dom.test.tsx -t 'domain-specific DNS upstream' --maxWorkers=1`。Xray 26.10.31 与 sing-box 1.14.4 的本机 DNS 查询实测均覆盖完整后缀和正则：命中时请求到指定上游并返回其答案，未访问回退上游。未运行历史版核心的正则实流验收；DNS/路由模块仍有其他缺口，完整门禁未运行。

### 2026-11-23 Xray 完整配置的安全节点提取

自动来源导入现能识别 Xray 完整客户端 JSON 配置，并从 `outbounds` 提取平台已建模的 HTTP、SOCKS、Shadowsocks、VLESS、VMess、Trojan 与 MASQUE 连接。直连、拦截和其他非连接出站会按原始序号提示；配置级路由、DNS、入站等设置提示未迁移。只导入可完整映射的节点；受支持协议中出现无法表达的连接字段仍使整份候选失败，不存部分快照。显式 Xray 节点列表保持原严格解析行为。

多服务器出站已扩展到全部已建模 Xray 连接协议：VLESS/VMess 的 `vnext` 和 Trojan/Shadowsocks/HTTP/SOCKS 的 `servers` 会按服务器拆分；带多个认证用户的出站也按用户拆分。每个节点保留自己的凭据及共享传输/TLS 设置，显示名不包含凭据，重复导入保持已有节点身份。Importer 回归覆盖 VLESS 多服务器与多账号、VMess 多服务器、Trojan/Shadowsocks/HTTP/SOCKS 多服务器；HTTP 来源导入验证 VLESS 节点进入接收快照，响应不泄露 UUID/密码。聚焦验收：`scripts/go.sh test -p=1 ./internal/importer ./internal/httpapi -run '^(TestParseXrayFullConfig(ExtractsConnectionsAndReportsOmittedSettings|ExpandsVLESSServerAndUserAlternatives|ExpandsVMessServerAlternatives|ExpandsProxyServerAlternatives)|TestXrayFullConfigSourceImportPublishesExtractedNodesAndWarnings)$' -count=1` 通过。覆盖 auto 识别、节点凭据与 TLS 字段、被跳过 outbound 的序号、全局设置诊断、API 创建来源以及普通响应不泄露密码。此功能是有诊断的连接提取，不是 Xray 全配置迁移或无损重导出；完整矩阵门禁仍未运行。

### 2026-11-23 订阅模板地区与来源自动分组核对

确认订阅模板的 `automaticGroups` 已按当前已选节点生成实际存在的地区组和来源组；地区缺失时归入“其他地区”，没有节点的组不会生成。组成员按稳定节点身份排序，来源组按来源 ID 区分，不依赖相同显示名称。模板可将所有来源组加入总选择组，并将地区组加入自动优选组。定向验收 `scripts/go.sh test -p=1 ./internal/reuse -run '^TestAutomaticTemplateGroups' -count=1` 通过。

此模板功能与服务器健康组的订阅快照跟进是不同路径。健康组跟进目前只同步已接受快照到已保存部署草稿；检查并发布后才会改变核心运行配置。该路径不会因本次地区/来源模板组验收而标记完成。

### 2026-11-23 订阅响应头与 gzip

订阅交付设置现在可配置自定义成功响应头和 gzip 压缩。系统保留缓存、传输、内容类型及平台生成的订阅元数据头；拒绝这些保留头、CORS 头、大小写重复、CRLF/控制字符和超限输入。启用 gzip 时按 `Accept-Encoding` 协商，并通过 `Vary: Accept-Encoding` 区分缓存；GET 压缩实体，HEAD 返回相同的响应元数据但不发送实体。设置页可保存、清空和在版本冲突后保留草稿。

定向验收通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestSubscriptionCustomHeadersAndGzipDelivery|TestSubscriptionTemplateDeliveryAndRevocation|TestAdminOperationsOpenAPI)$' -count=1`，`pnpm --dir web exec vitest run src/subscription-delivery.dom.test.tsx --maxWorkers=1`，`pnpm --dir web exec tsc --noEmit --pretty false`。HTTP 回归覆盖 header 注入/保留字段拒绝、gzip 可解压还原、`q=0` 不压缩、缓存变体和 HEAD 空响应。依据 [s-ui v1.6.5 release](https://github.com/alireza0/s-ui/releases/tag/v1.6.5) 的订阅自定义响应头与 gzip 能力；未做单独客户端兼容性测试。完整门禁仍未运行。

### 2026-11-23 Hysteria2 Gecko Mihomo 节点订阅

Mihomo 节点订阅现支持 Hysteria2 Gecko 混淆及可选最小/最大包长。Mihomo 导入和节点输出检查会保留包长并保护混淆密码；Salamander 仍不接受 Gecko 专用包长。界面不再将 Gecko 标记为仅 sing-box。

定向验收通过：`scripts/go.sh test -p=1 ./internal/render ./internal/importer -run '^(TestHysteria2OptionsAcrossClientFormats|Test.*Mihomo.*|Test.*Hysteria2.*)$' -count=1`，以及 `ROUTEWEAVER_MIHOMO_BIN="$PWD/bin/cores/mihomo" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeCompletedProtocolOptions/mihomo/hy2-gecko$' -count=1 -v`。后者用 Mihomo 1.19.32 原生检查生成的完整配置。没有运行独立客户端的实际流量测试；全量门禁仍未运行。

### 2026-11-23 Mihomo 固定 DNS 答案订阅

Mihomo 节点/完整配置现可交付静态 DNS 固定答案。配置渲染到顶层 `hosts`，不放在 `dns` 对象中；精确域名及 IPv4/IPv6 列表使用既有领域校验。之前的实验把 `hosts` 放在 `dns` 下，原生进程仍请求了默认解析器，因此没有交付；修正配置层级后，原样发布的 Mihomo 1.19.32 配置已通过隔离运行验收：请求域名解析到指定地址并到达本机隔离 HTTP 源站，默认 DNS 查询数为零。

聚焦检查通过：`scripts/go.sh test -p=1 ./internal/render -run '^TestStaticDNSAnswersRenderOnSupportedClients$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestStaticDNSAnswersPublishForMihomo$' -count=1`、`ROUTEWEAVER_MIHOMO_BIN="$PWD/bin/cores/mihomo" ROUTEWEAVER_CLIENT_PROCESS_TESTS=mihomo scripts/go.sh test -p=1 ./internal/httpapi -run '^TestNativePublishedClientDNSDomainRule/mihomo-static-answer$' -count=1 -v`。字段位置依据 [Mihomo hosts 文档](https://wiki.metacubex.one/en/config/dns/hosts/)；DNS 设置中的 `use-hosts` 说明见 [Mihomo DNS 文档](https://wiki.metacubex.one/en/config/dns/)。

### 2026-11-23 订阅编码协商拒绝不可接受响应

订阅 gzip 协商此前在客户端同时发送 `gzip;q=0` 与 `identity;q=0` 时仍返回未压缩实体。现按显式编码质量值和通配符计算 gzip/identity 可接受性；两种表示都被拒绝时返回 HTTP 406，并保留 `Vary: Accept-Encoding`。默认身份编码、显式拒绝 gzip、通配符和可接受 gzip 的行为保持区分。

定向回归通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSubscriptionCustomHeadersAndGzipDelivery$' -count=1`。该测试覆盖 gzip 解压还原、`q=0`、同时拒绝 gzip/identity 时的 406、HEAD 元数据和自定义响应头。完整门禁仍未运行。

### 2026-11-23 订阅与账户模块边界复核

订阅交付继续按固定矩阵核对：平台侧已有模板链接、显式格式参数与 User-Agent 协商、节点分享链接、Xray/Mihomo/sing-box 输出和节点重新导入等针对性证据；没有在当前环境运行独立 Shadowrocket、NekoBox、Hiddify 等 GUI 客户端，因此这部分客户端兼容性仍标为未验收，不能由服务端 HTTP 测试替代。

账户边界定向回归通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestFutureCycleAnchorOverviewDoesNotExposeEffectiveQuota|TestPolicyEditPreviewAndApplyPreserveLaterCycleAnchor|TestEntitlementAPIHonorsExplicitCycleAnchorLaterThanStart|TestSubscriptionDeviceLimitCoversFeedVariantsAndCanBeManaged|TestSubscriptionDeviceLimitSerializesConcurrentRegistration|TestBatchUserUsageResetCanRetryWithoutErasingNewUsage)$' -count=1`。覆盖未来周期锚点前的额度/路线隐藏、锚点时授权生效、存在用量后拒绝移动锚点、订阅设备名额变体与并发登记，以及批量重置重试不抹除新用量。此证据与此前的原生自动授权同步/周期重置验收相互补充，不是完整 HTTP API 或总门禁。

对照表中的账户限制维持明确边界：普通 Xray/sing-box 按已结算账本触发配置撤权，须等待 Agent 应用新 revision，不能描述成核心进程内实时逐字节限流；设备名额只认识客户端主动提交的 HWID，不能等同可信硬件身份。除非存在可验证的客户端身份协议与核心执行契约，不用 IP 或并发连接冒充设备绑定。两项不再作为本轮可通过 UI/配置渲染安全补齐的缺口。

2026-11-24 最终全量门禁的 Go race 阶段暴露两个过期测试夹具：WireGuard 原生测试把 HTTP 凭据放在监听，采样去重测试未声明 `CoreTrafficEnabled`。现分别改为按 principal 提供 HTTP 凭据、在采样夹具启用核心流量；三个定向用例在 `-race` 下通过：`ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray,sing-box ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -race -p=1 ./internal/agent -run '^(TestSingBoxCoreTrafficTotalsDeduplicateProcessSamples|TestNativeXrayAgentAppliesWireGuard|TestNativeSingBoxAgentAppliesWireGuard)$' -count=1`。全量门禁尚未完成：包级 race 批次随后在 `internal/integration` 运行时被中断；该包及后续 Web、API、浏览器、原生核心和打包阶段没有最终结果。

### 2026-12-01 原生来源导入的未迁移区段诊断

Mihomo、sing-box 与 Xray 完整配置导入仍只提取可表达的连接节点；`SourceSnapshot` 不承载完整客户端路由/DNS配置，因此不将这些设置伪装成已导入。现在诊断会列出输入中实际存在且属于固定白名单的未迁移区段，例如 `DNS`、`入站`、`路由`，用户审阅时能看到具体影响。未知键统一归为“其他配置”，不回显自定义键名或任何值。导入器、来源 HTTP API、审阅 DOM 与类型检查定向验证通过：`scripts/go.sh test -p=1 ./internal/importer -run '^(TestParseMihomoExtractsNodesAndReportsOtherConfig|TestParseSingBoxExtractsNodesNotInternalGroups|TestParseXrayFullConfigExtractsConnectionsAndReportsOmittedSettings)$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestXrayFullConfigSourceImportPublishesExtractedNodesAndWarnings$' -count=1`、`npm --prefix web test -- --maxWorkers=1 src/source-review-content.dom.test.tsx`、`npm --prefix web run typecheck`。完整配置的路由/DNS迁移及无损重新导出仍是独立未完成项；本次仅补准确诊断，不将其标为关闭。

### 2026-12-01 客户端分流配置导入

新增独立于来源快照的 Mihomo 配置导入预览：代理凭据进入当前用户的 Profile 草稿，静态代理组、`include-all` 成员、常见域名/IP/GeoIP/GeoSite 规则及 `MATCH` 默认去向映射到 Profile IR；预览本身不保存，确认后使用现有 Profile 保存与发布路径。HTTP 发布回归核对 `include-all` 最终展开的节点成员以及空白修整后的配置名称。代理提供者及客户端 DNS/运行设置尚未迁移；Mihomo RULE-SET 映射已在本节后续记录补齐。无法等价表达的规则和策略组选项拒绝导入，未导入的 DNS、地理数据等区段会列出，策略组图标/隐藏状态也会单独提示。导入 ID 不包含凭据。聚焦验收包含 importer 结构与拒绝测试、HTTP 预览/无保存/保存/发布/订阅规则回读，以及导入对话框的失败保留和遗漏提示：`scripts/go.sh test -p=1 ./internal/importer ./internal/httpapi -run 'MihomoProfileImport|ParseMihomoProfile' -count=1`、`npm --prefix web test -- --maxWorkers=1 src/mihomo-profile-import.dom.test.tsx`、`npm --prefix web run typecheck`、`git diff --check`。这只关闭 Mihomo 可表达规则的配置导入子项；完整 Mihomo、sing-box、Xray 配置无损迁移和导出仍未完成。

sing-box 配置导入新增 `outbounds` Profile 预览：selector/urltest 组、默认去向、域名后缀数组、简单域名/IP 规则转换为 Profile IR；DNS 和其他路由运行选项会列入遗漏提示。Mihomo 与 sing-box 共用文件/粘贴入口，预览后回到对应客户端目标的编辑器。导入器按 outbound tag 解析引用、拒绝重复 JSON/YAML 键和 YAML 锚点别名；sing-box 内置 direct/block 出站的附加参数会提示未迁移，不能表示的 block 组成员明确拒绝。Xray 完整配置尚未接入；DNS 与全配置无损重新导出未包含。sing-box 的复合/逻辑规则及规则集映射已在本节后续记录中补齐；组过滤和不能保留的默认选择仍明确拒绝或提示，不静默删改。Mihomo `RULE-SET` 现可映射到当前账号拥有的匹配资源：实际被规则引用的 provider 会显示兼容选项，远程资源按 URL/格式/行为/更新间隔精确匹配并保留客户端更新；已接纳本地文件按来源 URL、间隔、版本、格式和行为匹配并作为私有文件打包。用户需显式选择资源，检查过程不自动下载。导入 API 为 16 MiB 文件留出 JSON 编码上限，HTTP 回归覆盖大于默认 2 MiB 的有效配置。聚焦验收通过：`scripts/go.sh test -p=1 ./internal/importer ./internal/httpapi -run 'MihomoProfileImport|MihomoProvider|Mihomo' -count=1`、`ROUTEWEAVER_MIHOMO_BIN="$PWD/bin/cores/mihomo" ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/cores/sing-box" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeImportedClientProfiles$' -count=1`、`npm --prefix web test -- --maxWorkers=1 src/native-profile-import.dom.test.tsx`、`npm --prefix web run typecheck`、`scripts/go.sh run ./scripts/check-architecture` 和 `git diff --check`。原生配置解析实测 Mihomo 1.19.32 与 sing-box 1.14.4。该验收只证明两种格式已实现子集的映射与预览/发布路径，不等于完整配置迁移。

### 2026-12-01 Xray 分流配置导入

「我的订阅 → 导入配置」现支持 Xray JSON 的可表达部分：代理出站及凭据、freedom/blackhole、首个默认出站，以及按顺序的 field 规则中的 domain、ip、port、network 和 outboundTag/balancerTag。balancer 支持 leastPing 与 leastLoad，Xray 前缀 selector 会展开为具体节点，支持 fallbackTag；leastLoad 仅接受 RouteWeaver 当前 renderer 可等价重建的 burstObservatory 参数。另支持一个无歧义的 IP 字面量 DNS 上游（UDP、TCP、HTTPS 或 QUIC），多上游 fallback 与 DNS server 的 domain/expectedIPs 等选择条件会拒绝；DNS 全局运行选项会列入遗漏。所有目标按稳定 tag 转为可编辑 Profile 并以 Xray 26.10.31 为目标，预览不会持久化。入站等设置会在预览中列出。未知 matcher、其他规则字段、未知策略、不可映射的 group 成员和被规则引用的未知出站明确拒绝；未引用的未知出站显示遗漏提示。定向验收：`scripts/go.sh test -p=1 ./internal/importer ./internal/httpapi -run 'TestParseXrayProfile|TestXrayProfileImportPreviewMapsRulesWithoutSaving' -count=1`、`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeXrayImported(LeastLoad)?RoutingProfileConfiguration$|^TestNativeXrayImportedLeastLoadProfileConfiguration$' -count=1`、`npm --prefix web run typecheck`、`npm --prefix web test -- --maxWorkers=1 src/native-profile-import.dom.test.tsx`。原生 Xray 接受渲染结果。此路径不声称无损导入全部 Xray 配置；入站和完整配置导出仍未包含。

### 2026-11-26 账户凭据迁移与 VLESS route number

全量 native race 批次继续暴露旧测试输入把账号凭据放在共享监听上的问题。仅对仍使用旧单用户夹具的 renderer/integration 测试辅助函数做测试数据迁移：把 UUID、用户名、密码、flow 放入单个测试 principal，按旧 Egress/default action 推导相同默认动作；Shadowsocks 2022 的共享端点密钥保留在监听。明确验证“空 principal 监听保持关闭”的用例不做合成用户。端点协议 loopback、两跳路由、VMess/Trojan 矩阵、HTTP/mixed listener、TCP 选项和 VLESS route number 定向 race 验收通过；renderer 与 integration 的无原生核心完整 race 包也通过。

VLESS route number 的 Xray 渲染现允许 `defaultAction=reject` 下显式匹配的 `vless-route` 规则覆盖对应 principal 的 reject fallback；未命中的 route number 仍落到 reject。该行为由 native Xray 26.10.31 和 26.3.27 的端到端用例覆盖。全量门禁尚未重跑，不能将定向结果描述为完整验收。

### 2026-11-23 普通 sing-box 连接器 Multipath TCP

普通服务端连接器编辑器此前没有暴露模型已有的 `tcpMultiPath`，而 renderer 也未将该字段输出，导致其他 sing-box endpoint 表单已支持、普通 SOCKS/HTTP 等直连器却无法启用。现为直接 sing-box 连接器在 TCP 拨号设置中提供开关、保存该值并输出原生 `tcp_multi_path`；链式拨号仍由领域/renderer 拒绝。定向 UI 保存回归、API 保存/读取、renderer 输出回归和 sing-box 1.14.4 原生 `check` 均通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestServerConnectorLocalBindOptionsPersistThroughAPI$' -count=1`、`pnpm --dir web exec vitest run src/server-connector-connection.dom.test.tsx -t 'Multipath TCP on a direct sing-box connector' --maxWorkers=1`、`ROUTEWEAVER_STOCK_CORE_BIN_DIR="$PWD/bin/stock-cores" scripts/go.sh test -p=1 ./internal/render -run '^(TestServerConnectorMultipathTCP|TestNativeServerConnectorMultipathTCP)$' -count=1`、`pnpm --dir web exec tsc --noEmit --pretty false`。依据 [sing-box Dial Fields](https://sing-box.sagernet.org/configuration/shared/dial/)；本次验证证明配置可保存和被 1.14.4 接受，未验证宿主 Linux 内核及路径实际建立 MPTCP 会话。

### 2026-12-01 Mihomo DNS 配置导入

Mihomo 可编辑配置导入现把单个默认 DNS 上游及精确域名、`+.` 域名后缀策略写入 Profile IR，并随预览、保存和发布输出。支持 IP 字面量的 UDP/TCP/TLS/HTTPS/QUIC 上游；HTTPS 路径与端口保留。无法等价表达的 fallback、多个默认上游、域名形式的上游、GeoSite/GeoIP/Rule-Set 及 DNS 运行选项会拒绝或在预览列为未导入，不静默改变选择行为。Importer 的支持/拒绝用例、管理 API 预览—保存—发布—订阅回读，以及 Mihomo 1.19.32 原生配置检查通过：`scripts/go.sh test -p=1 ./internal/importer -run 'MihomoProfile|ParseMihomoProfile' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestMihomoProfileImportPreviewReturnsEditableProfileWithoutSaving$' -count=1`、`ROUTEWEAVER_MIHOMO_BIN="$PWD/bin/cores/mihomo" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeImportedClientProfiles/mihomo$' -count=1`。sing-box 可编辑配置导入现支持 IP 字面量的 UDP/TCP/TLS/HTTPS/HTTP3/QUIC 服务器、默认 resolver 和精确域名/后缀/关键词/正则规则；会拒绝不能保留的重叠规则顺序、复杂选择条件、未映射 resolver 等情况。sing-box importer 支持/拒绝用例、HTTP 预览—保存—发布—订阅回读，以及 sing-box 1.14.3 原生配置检查通过：`scripts/go.sh test -p=1 ./internal/importer -run '^TestParseSingBoxProfile(ImportsDNSResolversAndDomainRules|ReportsUnsupportedDNSOptionsAndRejectsChangedRules)$' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSingBoxProfileImportPreviewReturnsEditableProfile$' -count=1`、`ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/stock-cores/sing-box-1.14.3-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeImportedClientProfiles/sing-box$' -count=1`。Xray 可编辑配置导入现支持单个 IP 字面量 UDP/TCP/HTTPS/QUIC 上游，多 upstream fallback、基于域名/返回 IP 的 resolver 选择及未支持的传输会拒绝；Xray 26.10.31 与 26.3.27 原生配置检查通过。DNS bootstrap 主机名、尚未表达的 resolver 拨号/运行选项及不支持的规则选择器会拒绝或列为未导入。以上均为可编辑子集导入，不声称完整配置迁移。

### 2026-12-01 批量账户管理回归复核

批量服务方案分配、基础额度、账号启停、授权到期、暂停/恢复平台服务、个人限制继承/覆盖和可重试用量重置的 API 回归通过：`scripts/go.sh test -p=1 ./internal/httpapi -run '^(TestBatchUserServiceAssignment|TestBatchUserLimitOverrides|TestBatchUserBaseQuota|TestBatchUserEnabledStatus|TestBatchUserUsageResetCanRetryWithoutErasingNewUsage|TestBatchUserExpiryPreservesExistingAuthorization)$' -count=1`。管理界面对应的服务方案、额度、个人限制、选择保留、重置重试、到期及暂停/恢复操作通过：`npm --prefix web run test -- --maxWorkers=1 src/users-inventory-read-recovery.dom.test.tsx -t 'assigns a service plan|base quota|individual account limit|retains selected users|batch usage reset|batch expiry|for the selected users'`。这确认现有批量编辑入口及请求数据，不扩展为完整面板配置迁移；普通核心账号撤权仍需 Agent 应用新版本后生效，可信硬件设备绑定也不由此实现。

### 2026-12-01 sing-box 组合与逻辑路由导入

sing-box 可编辑配置导入不再因同一规则包含多个 matcher 字段而一概拒绝。已实现规则中跨字段 AND、域名/IP/网络同类列表 OR、端口与端口范围合并为 OR、源端口范围、接口地址、IP 版本、正向私有 IP、ICMP 网络条件、协议嗅探，以及嵌套 `logical` 规则的 AND/OR/取反树保真；协议嗅探会递归识别逻辑子规则。`route`、`reject`、`hijack-dns` 三类可表达动作也从配置导入到发布；其他动作及带额外拒绝参数的语义仍拒绝。递归深度限制为 32，单节点子规则限制为 10,000；显式 `false` 私有 IP 标志、不能表达的 network/protocol 或未知字段仍拒绝。ICMP 条件仅由 sing-box client renderer 接受，Xray、Mihomo 和服务端目标不把它伪装成 TCP/UDP；它要求 sing-box 支持的 TUN/WireGuard/Tailscale 等入口才有匹配流量，Profile 导入不声称创建这些入口。Importer 结构与拒绝回归、预览—保存—发布—订阅读取 API 回归和 sing-box 1.14.3 原生配置检查通过：`scripts/go.sh test -p=1 ./internal/importer -run '^TestParseSingBoxProfile' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSingBoxProfileImportPreviewReturnsEditableProfile$' -count=1`、`ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/stock-cores/sing-box-1.14.3-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^(TestNativeImportedClientProfiles/sing-box|TestICMPNetworkRouteIsSingBoxOnly|TestSingBoxServerRejectsClientOnlyICMPRules)$' -count=1`。匹配语义依据 [sing-box 路由规则字段定义](https://sing-box.sagernet.org/configuration/route/rule/) 和 [sing-box Rule Actions](https://sing-box.sagernet.org/configuration/route/rule_action/)；该子集不等于完整配置迁移。


### 2026-12-01 sing-box 规则集导入映射

sing-box 可编辑分流配置导入现支持将实际被规则引用的 `route.rule_set` 映射到当前账号已接纳的资源。本地候选按 source/binary 格式匹配后由用户明确选择（客户端原路径与平台内容寻址路径不同，不要求相等）；远程候选按格式、URL 和更新间隔精确匹配。多标签声明要求并展开 `{tag}`。预览不会下载配置中声明的 URL；远程 HTTP 客户端、初始路径、下载 detour、IP source 匹配等 Profile IR 无法保留的设置明确拒绝。额外或未引用的映射也会被拒绝。UI 对 sing-box 不显示 Mihomo 专用 behavior 字段。

聚焦验收：`scripts/go.sh test -p=1 ./internal/importer -run '^(TestParseSingBoxProfile|TestSingBox)' -count=1`、`scripts/go.sh test -p=1 ./internal/httpapi -run '^TestSingBoxProfileImportMapsOwnedRuleSet$' -count=1`、`ROUTEWEAVER_SINGBOX_BIN="$PWD/bin/stock-cores/sing-box-1.14.3-linux-amd64" scripts/go.sh test -p=1 ./internal/render -run '^TestNativeImportedClientProfiles/sing-box-rule-set$' -count=1`、`pnpm --dir web exec vitest run src/native-profile-import.dom.test.tsx -t 'sing-box rule sets' --maxWorkers=1`、`pnpm --dir web exec tsc --noEmit --pretty false`、`scripts/go.sh run ./scripts/check-architecture`、`python3 scripts/tickets.py check` 和 `git diff --check`。HTTP 用例覆盖已接纳文件的筛选、显式映射、预览 IR、配置保存与输出创建，并拒绝多余映射；sing-box 1.14.3 原生检查验证远程 source 规则集配置。真实外部 GUI 客户端导入仍未验收。完整 sing-box 配置迁移/无损导出不在该子项范围内。
