# 免费住宅 IP 备用线（自己的独立一条线）

这条线**完全是你自己的**，和弟弟的那条互不共用、流量分开算：

- 你自己的 URnetwork 账号和 API key；
- 你自己的 Render 服务；
- 你自己的连接密码（VLESS UUID）；
- 你自己 iPad 上的 Clash Mi 配置。

定位先说清：这只是**备用线**，不是主力。延迟偏高、免费流量少、闲置会休眠断线，不适合刷视频，**重要账号不要用它登录**。全程不绑卡、不充值、不花钱；任何一步要求绑卡或付费，**立刻停下来**，不要继续。

```
iPad 上的 Clash Mi ──VLESS / WebSocket / TLS──▶ Render 免费服务（本程序）
                                                    │ URnetwork Device
                                                    │ （钉在单个筛过的美国 provider 上）
                                                    ▼
                                                  互联网
```

## 第 0 步：准备账号（都用你自己的）

1. **GitHub**：用你自己的账号，需要完成邮箱验证。没有就先注册并验证邮箱。
2. **Render**：可以直接用 GitHub 登录，最省事。
3. **URnetwork**：在 **iPad** 上安装 URnetwork App，创建 Instant Account（即时账户）：不需要邮箱、手机号、密码，不绑卡。
   - 恢复词组**只由你自己保管**，不要发给任何人、不要进聊天、不要截图存云端。丢了账户就找不回来。
   - 建议再绑定一个你自己的邮箱登录方式，方便以后找回。
   - 在 App 的账户页里找到 **API key**（`urn_` 开头）。它只显示/只由你保管，**不要删掉 URnetwork 账号，也不要删这个 API key**，删了这条线就断了。
4. **Clash Mi**：在 iPad 上安装，需要用**外区 Apple ID** 下载免费版。

## 第 1 步：把代码放进 GitHub 仓库

1. 在 GitHub 新建一个仓库（比如 `my-relay-backup`）。
   - 仓库可以公开，但**绝不能放任何密钥**：API key、UUID、恢复词组都不许进仓库。公开仓库里只有无密钥代码是安全的。
   - 如果用私有仓库，之后要给 Render 授权访问这个仓库。
2. 把本目录里的**所有文件直接放在仓库根目录**，不要再套一层文件夹。也就是说仓库打开第一眼就能看到 `Dockerfile`、`render.yaml`、`README.md`、`go.mod`、`internal/`、`ur/` 等。
   - `clash-mi.yaml` 是模板（只有占位符），可以放；但你填好真实 UUID 的那份配置**不要**上传。
3. 检查一遍：仓库里搜一下 `urn_` 和你的 UUID，确认没有任何真实密钥。

## 第 2 步：在 Render 创建免费服务

1. Render 里选 **New → Blueprint**（会读仓库里的 `render.yaml`），或 **New → Web Service** 连上你的 GitHub 仓库，Runtime 选 Docker。
2. 实例档位认准 **Free**。提交前确认费用显示 **$0**。
   - ⚠️ 如果弹出绑卡、要求升级付费档、或费用不是 $0：**停下来**，不要绑卡、不要付款，回来告诉我。
3. 在 Render 后台填写环境变量（Environment Variables）。**密钥只填在这里**，不进 GitHub、不进聊天：

   | 变量 | 填什么 |
   |---|---|
   | `URNETWORK_API_KEY` | 你自己 URnetwork 账户页里的 API key（`urn_` 开头） |
   | `VLESS_UUID` | 你自己的连接密码，一个 UUID（自己生成一个，例如用任意 UUID 生成工具；生成后就固定用它） |
   | `URNETWORK_INSTANCE_ID` | 另一个你自己生成的 UUID，固定不变（让服务重启后还是同一个身份） |
   | `WS_PATH` | `/ws`（已在 render.yaml 里写好，一般不用改） |

   可选变量（一般不用填）：`URNETWORK_CLIENT_ID`（看日志里打印的 client id，填上可跨重启复用同一个 URnetwork client）、`UR_LOCATION_ID`、`EXIT_INFO_URL`、`MAX_FRAUD_SCORE`、`SCREEN_ALLOW_UNKNOWN=1`（出口检测字段不全时放宽，见下方排查）。
4. 部署后记下你的服务地址，形如 `https://my-relay-backup.onrender.com`。打开 `https://<你的地址>/healthz`，看到 `ok: provider ... pinned` 就说明出口已筛好；看到 `starting: screening providers` 说明还在筛，等一两分钟刷新。
   - 程序监听 Render 给的 `PORT` 环境变量并绑定 `0.0.0.0`，这是 Render 的硬性要求，代码里已经处理好，你不用填 PORT。

### Render 免费档的脾气（提前知道，免得慌）

- **带宽**：免费额度双向计数（进+出都算），实际可用约 **2.5GB/月**。超了会暂停到下个月，**不扣钱**（前提是你没绑卡、没开付费）。
- **休眠**：闲置 15 分钟休眠，下次连接唤醒约 **1 分钟**，第一次打开慢是正常的。
- **内存** 512MB，所以这条线只适合轻量使用，别指望它跑大流量。

## 第 3 步：iPad 上配置 Clash Mi

1. 打开 `clash-mi.yaml` 模板，替换两处占位符：
   - `<RENDER_HOST>` → 你的 Render 地址（不带 `https://`，例如 `my-relay-backup.onrender.com`）；
   - `<VLESS_UUID>` → **和 Render 后台 `VLESS_UUID` 完全一致的那个值**。去 Render 后台核对着抄，**不要重新生成**，两边不一致会被直接拒绝连接。
2. 把填好的配置导入 iPad 上的 Clash Mi（文件导入或粘贴导入都可以，界面以你装的版本为准）。
3. 选中「住宅备用线」节点，打开开关。规则里已加 `NETWORK,UDP,REJECT` 堵住 WebRTC 的 UDP 泄露，再 `MATCH` 到代理组。
4. 验证：在 iPad 浏览器打开 IP 查询页，出口应该是美国住宅 IP。再打开 IPPure 看一眼：住宅、低风险分。分数不用追求满分，纯净度约 95% 以上就够了。

## 程序是怎么工作的（简版）

- 入口：VLESS over WebSocket，UUID 鉴权，只走 TCP。TLS 由 Render 边缘终止，所以 Clash 端 `tls: true`、端口 443，程序内部是普通 HTTP/WS。
- WebSocket 适配器自己用 `ReadMessage/WriteMessage` 读写帧。**千万不要**用 gorilla/websocket 的 `Conn.NetConn()`——它返回原始 TCP、绕过 WebSocket 帧，本地自测（客户端服务端都用 NetConn）会假通过，真实客户端一连就断。本仓库的测试用的是真实 WebSocket 客户端，就是为了防这个假通过。
- 出口：普通 URnetwork device client + 官方 SDK（`github.com/urnetwork/sdk/v2026`），用 `device.SetConnectLocation` 把出口钉在单个 provider 的 `ClientId` 上；拨号走 `device.DialContext`。
- 筛选：枚举美国 provider → 逐个钉上 → 透过设备查出口 IP 信息（默认 IPPure `https://my.ippure.com/v1/info`）→ 选住宅、低风险分、黑名单无命中的。出口会轮换/下线，所以程序每 30 分钟复查一次当前出口，连续拨号失败也会自动重筛。没筛到干净出口之前，连接会等待而不是从未筛过的出口漏出去。

## 核实过的 API 与弟弟说法不一致的地方（重要）

写代码时查了 URnetwork 官方文档和 SDK 源码（2026-12-31），有几处要纠正/补充：

1. **API key 不能直接当设备凭据用。** `urn_` 开头的 API key 是整个网络的根凭据。正确做法是先用它调用 `POST /network/auth-client`（SDK 里是 `AuthNetworkClientSyncWithContext`）换一个带 clientId 的 client JWT，再用这个 JWT 建 Device。代码里已经这样做了。
2. **hosted proxy 确实不能用**（免费档会报 Pro 要求），所以代码里 `auth-client` **不带** `proxy_config`，建的是普通 device client。这一点和弟弟说的一致。
3. **SDK 里有 `ExitClass: "residential"` 这种“只要住宅出口”的筛选，但它是 Pro 专属**，免费网络会被拒。所以代码里没用它，住宅与否靠我们自己查出口 IP 判断。
4. 旧的 `find-locations` / `find-providers` 接口已被服务器移除；现在用 `find-provider-locations` + `FindProviders2`。代码已按新接口写。
5. IPPure 那个接口的返回字段格式没能从公开文档核实，所以解析代码做了容错（认多种字段名），且**字段缺失时默认判定为不干净**（宁可不用，也不乱用）。如果日志里一直是 “unknown” 类拒绝，说明字段名对不上，把 `/healthz` 和日志发我，我来对字段；临时可设 `SCREEN_ALLOW_UNKNOWN=1` 放宽。
6. 本地只编译/测试了核心协议包（VLESS、wsStream、筛选解析）；URnetwork 适配层（`ur/`）因为本机没有 Go 1.27 工具链、且没有你的账号可实测，**没有实际编译和连通验证过**，第一次在 Render 上构建就是第一次真编译。如果构建报错，把 Render 的构建日志发我修。

## 常见排查

- **Clash 连不上、秒断**：先核对 UUID 两边是否完全一致；再看 Render 日志有没有 `vless header: uuid mismatch`。
- **`/healthz` 一直 starting**：看 Render 日志里 provider 被拒的原因。一直 unknown → 见上面第 5 点；一直 dial 失败 → provider 质量差，等自动重筛或重启服务。
- **第一次连接等很久**：Render 休眠唤醒约 1 分钟，正常。
- **突然不能用了**：先看是不是 Render 免费带宽用完暂停（下月恢复，不扣钱）；再看 URnetwork 账号/API key 还在不在（**不要删**）。
- **任何页面要求绑卡/付费**：停。不要绑，不要付，回来告诉我。

## 目录说明

- `pkg/relay/` 核心协议：wsStream 适配器、VLESS 解析、出口筛选判定、HTTP/WS 服务（有测试）。
- `cmd/relay/` 仅核心的本地测试入口（直连出口，**不是**这条备用线，不要部署它）。
- `ur/cmd/relay-ur/` 真正部署的程序：URnetwork 适配 + provider 筛选 + 中转。
- `Dockerfile` / `render.yaml` Render 部署文件。
- `clash-mi.yaml` iPad Clash Mi 配置模板（占位符）。
