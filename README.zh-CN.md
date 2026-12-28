<p align="center"><img src="internal/brand/assets/logo.svg" width="96" alt="Manager Key Pro 标志"></p>

<h1 align="center">Manager Key Pro</h1>

<h3 align="center">用你自己的 CLIProxyAPI 对外出售 API</h3>

<p align="center">客户自助注册、用钱包购买套餐，立即获得密钥。<br>
你来设置额度和价格，并查看每次调用的费用。</p>

<p align="center"><a href="#安装"><b>三步安装</b></a> · <a href="docs/INSTALL.md">完整指南（英文）</a> · <a href="https://github.com/nguyenha935/manager-key-pro/releases">版本发布</a> · <a href="README.md">English</a> · <a href="README.vi.md">Tiếng Việt</a></p>

![创建套餐，以客户身份购买，然后查看日志](docs/images/demo.gif)

[CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)（CPA）已经把你的所有提供商账号汇集到一个 API。它缺少的是客户。Manager Key Pro（MKP）是补上这一部分的插件：账号、钱包、套餐、密钥、计费，以及一个让客户自助办理的网站。

| 没有 MKP | 使用 MKP |
|---|---|
| 通过聊天逐个发放密钥 | 客户购买套餐后立即获得密钥 |
| 不知道谁用了什么 | 每次调用都记录密钥、模型、来源账号、Token 和费用 |
| 一个重度用户耗尽所有人的账号 | 按 5 小时、每周或任意周期设置额度，并可为每个账号设置上限 |
| 手工记录谁付了钱 | 有钱包、订单和逐条可查的账本 |
| 价格靠猜 | 公开价格表自动更新，你在其上加价 |
| 只有聊天模型 | 同一个密钥还可使用 Embeddings、Rerank、Gemini Live 和 Decision |

**适合：** 向客户或朋友开放 API 的人、需要为每位成员分配预算的团队负责人，以及希望为自己的应用使用限额密钥的开发者。

**运行轻便。** 一个插件文件加一个 SQLite 数据文件，不需要数据库服务器或单独的 Web 服务。提供 Linux、macOS 和 Windows 版本，支持 amd64 和 arm64。CPA 中已配置的密钥照常使用。

## 客户专属页面

客户自行注册、购买套餐、获取密钥并查看用量，无需联系你。

| | |
|---|---|
| ![客户控制台](docs/images/zh-CN/portal-home.jpg) | ![套餐商店](docs/images/zh-CN/portal-shop.jpg) |

- **购买后立即获得密钥。** 扣款、创建密钥和记录订单同时完成，或同时不发生。
- **使用密码或 Telegram 登录。** 使用 Telegram 时，只需填写机器人名称和令牌。
- **预付费或后付费钱包。** 可信客户可以欠费至你设置的信用额度。
- **推荐奖励。** 固定金额或多级百分比，在被邀请人充值时发放。
- **客户自行管理密钥。** 泄露时重新生成、按 IP 限制、随时再次复制。
- **无需账号即可查询密钥。** 粘贴密钥即可查看剩余额度、图表和日志。

## 按你的方式销售套餐

按金额、Token 或调用次数计量。每 5 小时、每周或任意小时数重置，并可在一个套餐中组合多个限制。

![一个密钥包含两个套餐，每个套餐有多个限制](docs/images/zh-CN/key-quota.jpg)

- **一个密钥可有多个套餐。** 第一个用完后自动使用下一个，客户加购无需更换密钥。
- **为每组模型单独设限。** 例如两个模型每 5 小时 800 万 Token，其余按金额计算。
- **销售条件。** 可售份数、每位客户购买次数、停止销售日期、免费试用套餐。
- **为你的来源账号设置上限。** 按账号、按套餐、按密钥，或设置一个共用上限。
- **套餐用完后从钱包扣费。** 为哪个密钥开启，哪个密钥就继续使用余额。

## 每一笔费用都可追溯

输入 Token、缓存读取、缓存写入和输出 Token 各有单价。打开任意一次调用，就能看到费用是如何得出的。

![一次调用：三个 Token 来源、各次尝试和结算明细](docs/images/zh-CN/request.jpg)

- **三个数据来源并列显示：** 提供商上报、CPA 记录和插件自行计数。凡是估算的地方都会注明。
- **价格表自动更新，** 来自 LiteLLM、models.dev 和 OpenRouter，包括长请求的价格档位。需要时可覆盖单个模型的价格。
- **用倍率设置利润：** 按提供商、按来源账号，或为单个密钥打折。
- **失败的调用：** 没有返回内容则不收费；中途中断则只收取已返回或已处理的部分。

## 一个名称，多个备用模型

取一个名称，例如 `assistant`，再把模型按顺序排好。第一个模型出错或额度用尽时，下一个模型会接着回答，客户那边无需任何改动。

- **只写模型名称。** 由哪个来源提供服务由 CPA 决定，与直接调用该模型时相同。
- **按顺序或分配调用。** 可按权重分配，组合里还可以包含另一个组合。
- **出错的模型一目了然。** 组合标签页显示每个模型的成功次数、失败次数、冷却时间和最近一次错误。
- **按实际回答的模型计费。** 失败的尝试不收费。
- **一键导入** Model Router 插件中的组合。

## CPA 没有的四类 API

与聊天调用共用密钥、套餐和钱包。

| API | 路径 | 可配合使用 |
|---|---|---|
| Embeddings | `/v1/embeddings` | OpenAI 库；来源支持 OpenAI、Gemini 和 Voyage 格式，支持的模型可使用图片和视频 |
| Rerank | `/v1/rerank`、`/v2/rerank` | Cohere、Jina 和 Voyage 库，按各家的格式返回 |
| Gemini Live | WebSocket | google-genai 库；按每轮对话计费 |
| Decision | `/v1/systemone` | TypeSafe SDK，只需更换地址和密钥 |

聊天仍通过 CPA：OpenAI Chat、Responses、Claude 和 Gemini 格式都会计费。

## 管理页面

直接在 CPA 中打开，跟随 CPA 中选择的语言：英语、越南语、简体中文和繁体中文。支持浅色和深色主题，电脑和手机均可使用。

| | |
|---|---|
| ![按模型统计的 30 天用量](docs/images/zh-CN/usage.jpg) | ![密钥列表](docs/images/zh-CN/keys.jpg) |
| ![创建套餐](docs/images/zh-CN/plan-form.jpg) | ![日志](docs/images/zh-CN/logs.jpg) |
| ![价格倍率](docs/images/zh-CN/multipliers.jpg) | ![Rerank 来源](docs/images/zh-CN/rerank.jpg) |
| ![深色主题](docs/images/zh-CN/dark.jpg) | ![操作日志](docs/images/zh-CN/audit.jpg) |

## 一次调用的过程

1. **密钥。** 检查状态、有效期、IP 和允许的模型。
2. **套餐。** 使用第一个仍有额度的套餐；全部用完后，如果密钥允许则使用钱包。
3. **来源账号。** 在密钥和套餐允许、且未达到上限的账号中选择。
4. **提供商。** 由 CPA 调用并回复客户。
5. **结算。** 只收费一次，并写入账本。

MKP 使用 CPA 的插件接口，不修改 CPA。

## 安全与运维

- 密钥和来源密钥使用 AES-256-GCM 加密。密码使用 argon2id 哈希。
- 默认不保存对话内容。开启内容记录后，会在你设置的期限后自动删除。
- “客户门户”标签页会为你的机器生成 Cloudflare Tunnel、Caddy 和 nginx 示例，并已阻止访问 CPA 的管理路径。
- 调用明细在 90 天后自动删除，数据文件不会无限增大；余额、额度和累计总数保持不变。期限可在设置中修改。
- 一键备份，系统运行时也可以进行。每次升级数据之前，插件也会自动备份一份。
- 对价格、套餐、密钥和钱包的所有更改都会写入操作日志。

## 安装

需要支持插件的 CPA 8.1.2 或更高版本。

1. 在 CPA 管理页面中打开插件商店，安装 **Manager Key Pro**。也可以从[发布页面](https://github.com/nguyenha935/manager-key-pro/releases)下载适合你系统的安装包。
2. 生成加密密钥，填入插件配置中的 `encryption_key`，然后重启 CPA。请保留一份副本：丢失后将无法读取已保存的密钥。

   ```bash
   openssl rand -hex 32
   ```
3. 在 CPA 菜单中打开 **Manager Key Pro**，创建第一个套餐。在 **系统 · 设置** 中开放注册，或自行创建用户，然后把客户门户的地址发给客户。

包含 Docker、域名、更新和四类扩展 API 的完整指南：[docs/INSTALL.md](docs/INSTALL.md)（英文）。

## 使用前须知

- 没有内置支付网关。你可以手动为钱包充值，或通过 webhook 接入自己的机器人或支付网关。
- 没有价格的模型会免费提供。“价格”页面会列出这些模型，方便你设置价格。
- 最后一次调用可能略微超出额度：只要套餐还有余量，该次调用就会完整执行，下一次才会被拦截。
- 四类扩展 API 运行在客户门户端口上。如需与 CPA 共用域名，请按示例按路径拆分。它们需要 API 密钥，不能使用 OAuth 账号。
- MKP 在单台机器上运行。多台服务器不能共用一个数据文件。

## 开发

代码注释和开发说明为越南语：[docs/PHAT-TRIEN.md](docs/PHAT-TRIEN.md) 和 [ARCHITECTURE.md](ARCHITECTURE.md)。安全漏洞请按 [SECURITY.md](SECURITY.md) 报告。

截图来自真实运行的插件，客户和数据均为虚构。

## 作者

由 **Nguyen Thanh Ha**（[@nguyenha935](https://github.com/nguyenha935)）开发和维护。如果 MKP 对你有帮助，欢迎点一颗星，让更多 CPA 用户找到它。问题和建议请提交到 [Issues](https://github.com/nguyenha935/manager-key-pro/issues)。

基于 [MIT](LICENSE) 许可证发布。组合的路由部分改编自 [cpa-plugin-model-router](https://github.com/markhuangai/cpa-plugin-model-router)，同样采用 [MIT](internal/combo/LICENSE-model-router.txt) 许可证。
