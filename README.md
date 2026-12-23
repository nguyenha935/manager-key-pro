<h1 align="center">Manager Key Pro</h1>

<p align="center">Turn CLIProxyAPI into a paid API service.<br>
Customer accounts, wallets, plans, metered keys and token billing, in one plugin.</p>

<p align="center"><a href="docs/INSTALL.md">Install</a> · <a href="https://github.com/nguyenha935/manager-key-pro/releases">Releases</a> · <a href="README.vi.md">Tiếng Việt</a></p>

![Create a plan, buy it as a customer, then open the request log](docs/images/demo.gif)

Manager Key Pro (MKP) is a plugin for [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) (CPA). CPA gives you one API in front of your provider accounts. MKP adds what you need to share or sell that API: who may call, how much, at what price, and a site where customers look after themselves.

- One plugin file and one SQLite data file. No separate database or web server.
- Admin page inside CPA, customer portal on its own port. English and Vietnamese, light and dark.
- Linux, macOS and Windows, on amd64 and arm64. Needs CPA 8.1.2 or later, the build with plugin support.
- Keys already set in CPA keep working as before.

## A portal for your customers

Customers sign up, buy a plan, get a key and follow their usage without writing to you.

| | |
|---|---|
| ![Customer dashboard](docs/images/en/portal-home.jpg) | ![Plan shop](docs/images/en/portal-shop.jpg) |

- **A key right after purchase.** Charging the wallet, creating the key and recording the order succeed or fail together.
- **Password or Telegram sign-in.** For Telegram you only enter the bot name and token.
- **Prepaid or postpaid wallets.** Trusted customers can go below zero, down to the credit limit you set.
- **Referral rewards.** A fixed amount or a percentage over several levels, paid when a referred customer tops up.
- **Self-service keys.** Issue a new key string after a leak, limit a key to certain IPs, copy it again later.
- **Check a key without an account.** Paste a key to see its remaining quota, charts and log.

## Plans the way you want to sell them

Measure by money, tokens or requests. Reset every 5 hours, every week or any number of hours, and put several limits in one plan.

![A key with two plans and several limits](docs/images/en/key-quota.jpg)

- **Several plans on one key.** When the first runs out, the next one takes over. Customers buy more without changing keys.
- **Limits per model group.** For example 8 million tokens every 5 hours for two models, and the rest by money.
- **Sale rules.** Number of seats, purchases per customer, end date, free trial plans.
- **Caps on your own accounts.** Per credential, per plan, per key, or one cap for everybody.
- **Spill over to the wallet.** Turn it on for a key and it keeps running on the balance when its plans run out.

## Billing you can check

Input, cache read, cache write and output tokens each have their own price. Open any request to see why it cost what it did.

![One request: three token sources, attempts and settlement](docs/images/en/request.jpg)

- **Three token counts side by side:** what the provider reported, what CPA recorded and what the plugin counted. Estimates are marked as estimates.
- **Prices update themselves** from LiteLLM, models.dev and OpenRouter, including tiers for long requests. Override any model.
- **Margins by multiplier:** per provider, per credential, or a discount for one key.
- **Failed requests:** nothing delivered means nothing charged. A broken stream is charged for the part that was delivered or processed.

## Four APIs CPA does not have

They use the same keys, plans and wallets as chat requests.

| API | Path | Works with |
|---|---|---|
| Embeddings | `/v1/embeddings` | OpenAI client libraries; sources in OpenAI, Gemini and Voyage format, images and video on models that accept them |
| Rerank | `/v1/rerank`, `/v2/rerank` | Cohere, Jina and Voyage client libraries, each answered in its own format |
| Gemini Live | WebSocket | The google-genai library; billed per turn |
| Decision | `/v1/systemone` | The TypeSafe SDK with a different base URL and key |

Chat keeps going through CPA: OpenAI Chat, Responses, Claude and Gemini formats are all billed.

## The admin page

| | |
|---|---|
| ![Usage by model over 30 days](docs/images/en/usage.jpg) | ![Keys](docs/images/en/keys.jpg) |
| ![Create a plan](docs/images/en/plan-form.jpg) | ![Request log](docs/images/en/logs.jpg) |
| ![Price multipliers](docs/images/en/multipliers.jpg) | ![Rerank sources](docs/images/en/rerank.jpg) |
| ![Dark theme](docs/images/en/dark.jpg) | ![Audit log](docs/images/en/audit.jpg) |

## How a request is handled

1. **Key.** Status, expiry, IP and allowed models are checked.
2. **Plan.** The first plan with quota left is used, then the wallet if the key allows it.
3. **Credential.** Chosen among those the key and plan may use and that are under their caps.
4. **Provider.** CPA makes the call and answers the customer.
5. **Settlement.** The request is charged once and written to the ledger.

MKP uses CPA's plugin interface and does not patch CPA.

## Security and operations

- Key strings and source keys are encrypted with AES-256-GCM. Passwords are hashed with argon2id.
- Conversations are not stored by default. If you turn on content logging, it is deleted after the time you set.
- The Customer portal tab fills in Cloudflare Tunnel, Caddy and nginx samples for your machine, with CPA's management routes blocked.
- Backup is one button and works while the service runs. A copy is also taken before each data upgrade.
- Changes to prices, plans, keys and wallets are written to an audit log.

## Install

1. In the CPA management page, open the plugin store and install **Manager Key Pro**. Or download the package for your system from [Releases](https://github.com/nguyenha935/manager-key-pro/releases).
2. Create an encryption key, put it in the plugin configuration as `encryption_key`, and restart CPA. Keep a copy: without it, stored keys cannot be read.

   ```bash
   openssl rand -hex 32
   ```
3. Open **Manager Key Pro** in the CPA menu, create your first plan and give customers the portal address.

The full guide covers Docker, domains, updates and the extra APIs: [docs/INSTALL.md](docs/INSTALL.md).

## Good to know

- There is no built-in payment gateway. Top up wallets by hand, or connect your own bot or gateway through the webhook.
- A model without a price is served free. The Pricing page lists these models so you can set one.
- The last request can go slightly over a quota: a plan with room left serves the whole request, and the next one is blocked.
- The four extra APIs run on the customer portal port. To share one domain with CPA, split it by path as in the samples. They need API keys and do not work with OAuth accounts.
- MKP runs on one machine. Several servers cannot share one data file.

## Development

```bash
go test -buildvcs=false ./...
bash scripts/webcheck/run.sh
```

Code comments and developer notes are in Vietnamese: [docs/PHAT-TRIEN.md](docs/PHAT-TRIEN.md) and [ARCHITECTURE.md](ARCHITECTURE.md). Report security problems privately, see [SECURITY.md](SECURITY.md).

The screenshots show the real plugin with made-up customers and numbers.

[MIT](LICENSE)
