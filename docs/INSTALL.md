# Installing and publishing

This guide is for operators who install Manager Key Pro (MKP) into a
CLIProxyAPI (CPA) server. It answers three questions: where MKP gets CPA's
configuration, where the data file lives, and how customers reach both the API
and the customer portal.

Everything below is also shown on the admin page, under **System · Paths** and
**System · Customer portal**. The admin page builds its configuration samples
from the real values of the running machine, so prefer reading it there.

## 1. Install the plugin

You need CLIProxyAPI 8.1.2 or later, **the build with plugin support**: the download without the
`_no-plugin` suffix. Packages are available for Linux (amd64, arm64), macOS (arm64, amd64) and
Windows (amd64, arm64).

### Step 1: CPA keys

In CPA's `config.yaml`, set the management key and at least one client key. Both entries already
exist in CPA's sample file, so **edit them in place** and do not add a second entry:

```yaml
management:
  secret-key: "<management key>"  # a long string you choose
  allow-remote: false             # true if you need to open the management page from another machine
access:
  api-keys:
    - "<CPA's own key>"           # openssl rand -hex 32
```

- The old file layout (before CPA 8) calls these two entries `remote-management.secret-key` and
  `api-keys` at the root of the file. If a file has both layouts, CPA uses the new one, even when the
  value there is empty.
- If `secret-key` is empty, CPA turns off every management endpoint and MKP's admin page cannot
  load anything.
- MKP uses the first key in `api-keys` to read CPA's model list. With no key, that list is empty.
  **Do not give this key to customers**: calls made with it are not charged to anyone. CPA's sample
  file ships with `your-api-key-…` keys that everyone knows, so replace all of them.

### Step 2: encryption key

MKP encrypts the keys it creates with a key of its own. Generate it **once** with
`openssl rand -hex 32` and store a copy somewhere other than the server, together with your backups:
if you lose it, the keys already created can no longer be read. Pass it to CPA through an environment
variable:

- **systemd**: run `systemctl edit <CPA service>` and add

  ```ini
  [Service]
  Environment=MKP_ENCRYPTION_KEY=<64 hex characters>
  ```

- **Docker Compose**: add `MKP_ENCRYPTION_KEY=<64 hex characters>` to the `.env` file, and in the CPA
  service

  ```yaml
  environment:
    - MKP_ENCRYPTION_KEY=${MKP_ENCRYPTION_KEY}
  ```

- **Run by hand**: `export MKP_ENCRYPTION_KEY=…` in the same terminal that will run CPA.

Without the key the plugin still runs, but creating a key, changing a key string and revealing a key
again are all refused, and the admin page says which variable is empty.

### Step 3: declare the plugin

CPA running directly on the machine:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    manager-key-pro:
      enabled: true
      encryption_key: env:MKP_ENCRYPTION_KEY
      portal_listen: 127.0.0.1:8788            # customer portal, the default; see section 3
```

If CPA runs in Docker, replace the `portal_listen` line with the two lines below. You must set them
**from the start**: if the data file is outside a volume, all customers, wallets and keys are lost when
the container is recreated.

```yaml
      portal_listen: ":8788"                   # publish with -p 127.0.0.1:8788:8788
      db_path: /CLIProxyAPI/plugins/mkp.db     # a folder on a mounted volume
```

When CPA runs directly on the machine, leaving the two path settings `db_path` and `cpa_config_path`
**empty** is correct: MKP finds them itself (section 2).

### Step 4: install the library

Choose one way:

- **From CPA's plugin store**: restart CPA, open the CPA management page, go to the plugin store,
  select Manager Key Pro and click install.
- **By hand**: download the package for your operating system and architecture from the
  [releases page](https://github.com/nguyenha935/manager-key-pro/releases) together with its
  `.sha256` file, then

  ```bash
  sha256sum -c manager-key-pro_*_linux_amd64.zip.sha256
  unzip manager-key-pro_*_linux_amd64.zip manager-key-pro.so -d plugins/linux/amd64/
  ```

  and restart CPA. macOS uses a `.dylib` in `plugins/darwin/<architecture>/`, Windows uses a `.dll`
  in `plugins/windows/<architecture>/`. The architecture is `amd64` or `arm64`.

Once the plugin is loaded, the admin page is under **Manager Key Pro** in the menu of the CPA
management page (`http://<server>:8317/management.html`).

New accounts are closed at first. To let customers sign up themselves, turn on **Allow new accounts to sign up** in
**System · Settings**; otherwise create each user in **Users**.

Both pages are available in English, Vietnamese, Simplified and Traditional Chinese.

- **The admin page** uses the language chosen in the CPA panel and changes with it. If CPA is set to a language
  MKP does not have, the page is in English.
- **The customer portal** has a language menu at the right end of the top bar. Until a customer picks a language,
  the portal follows the customer's device when **Customer portal follows the customer's device language** is on in
  **System · Settings** (on for a new install), and otherwise uses the default language.
- **The default language** in **System · Settings** is also used for error messages returned to clients, Telegram
  bot messages and the lines MKP writes to the CPA log. A new install takes it from the CPA panel the first time
  the admin page is opened.

## 2. Paths

### CPA's config.yaml

MKP reads this file to get the credential catalog, the prices per provider, the
combos of the Model Router plugin and CPA's API port. MKP never writes to it. It
looks for the file in this order:

1. The path entered by hand in **System · Paths** (takes effect at once, no
   restart needed).
2. `cpa_config_path` in the plugin configuration.
3. Automatic search, using **the same rules CPA uses to pick its own file**. MKP
   runs inside the CPA process, so it can read CPA's actual command line,
   environment variables and working directory:
   - Postgres, object or git storage mode (variables `PGSTORE_DSN`,
     `OBJECTSTORE_ENDPOINT`, `GITSTORE_GIT_URL`): the file is at
     `<store folder>/config/config.yaml`;
   - the `-config <path>` flag (also `--config`, `-config=`, `--config=`);
   - otherwise: `config.yaml` in CPA's working directory.

A candidate is accepted only if the file can be read and declares CPA's port
(`port` or `server.port`). If no file is found, every admin page shows a warning
banner with an input field, a **Check** button and a **Save** button.

How to find the file yourself when the banner appears:

| How CPA runs | Where config.yaml is |
|---|---|
| systemd | `systemctl cat <service>`: `<WorkingDirectory>/config.yaml`, unless `ExecStart` has `-config` |
| Official Docker image | `/CLIProxyAPI/config.yaml` inside the container; on the host, the mounted file (`CLI_PROXY_CONFIG_PATH`, default `./config.yaml`) |
| Run by hand | the folder you were in when you ran the command, or the path after `-config` |
| Not sure | `ps aux \| grep -i cli-proxy` to see the flags, then `readlink /proc/<PID>/cwd` |

### Data file

The data file is opened **before** any setting on the admin page is read, so its
location can only be set with `db_path` (restart CPA after changing it).

- `db_path` set: MKP uses exactly that path and creates the parent folder. If it
  fails, the plugin reports an error. It does not silently use another file, so
  your data is never split in two.
- Empty: `mkp.db` next to CPA's `config.yaml`. If a file already exists there, it
  is always used. Only when there is no file yet and the folder is not writable
  does MKP use the system user's configuration folder
  (`~/.config/manager-key-pro/mkp.db`), and it shows a warning.
- **Docker**: if the data file is not on any volume, the admin page shows a
  warning, because recreating the container loses the data. Set `db_path` to a
  folder on a mounted volume, for example `/CLIProxyAPI/plugins/mkp.db`.

## 3. Publish to customers

Customers need **two** addresses:

- **API**, served by CPA (port 8317 by default): customers enter `https://<domain>/v1`
  as the base URL in their client, with a key issued by MKP. The key must be in a header
  (`Authorization: Bearer`, `x-api-key` or `x-goog-api-key`); a key in the URL
  (`?key=`) is refused, except for Gemini Live.
- **Customer portal**, served by MKP (`portal_listen`, default `127.0.0.1:8788`,
  path `/user`): view keys, quota and logs, and buy plans.

By default the customer portal port listens only on the machine itself, because it is plain HTTP and
receives passwords. **If CPA runs in Docker**, you must set `portal_listen: ":8788"`, otherwise the
port only listens inside the container; restrict it on the Docker side with
`-p 127.0.0.1:8788:8788`.

The simplest setup is **one domain split by path**: `/user`, `/v1/embeddings`,
`/v1/rerank`, `/v2/rerank`, `/v1/systemone` and the Gemini Live path `/ws/google.ai.generativelanguage…` go to
the customer portal, and every other path goes to CPA. The admin page shows the **API address for customers**
and configuration samples already filled in with this machine's values.

`/v1/embeddings`, `/v1/rerank`, `/v2/rerank`, `/v1/systemone` and Gemini Live go to the
customer portal port because CPA has none of these four APIs. MKP serves them itself, see sections 5, 6 and 7.

**CPA's management page must not be reachable from the Internet.** With a proxy or tunnel on the same
machine, CPA sees every call as coming from `127.0.0.1`, so `allow-remote: false` does not keep
outsiders out. A few wrong keys from anyone also lock the management page for 30 minutes. The samples
below return 404 for those paths. To open the management page remotely, run
`ssh -L 8317:127.0.0.1:8317 <server>` and go to
`http://127.0.0.1:8317/management.html`.

### Named Cloudflare Tunnel (recommended)

No open ports needed. You need a domain that is already on Cloudflare.

```bash
cloudflared tunnel login
cloudflared tunnel create cpa
cloudflared tunnel route dns cpa api.example.com
```

`/etc/cloudflared/config.yml`: entries with a `path` must come **before** the entry that has only a
hostname:

```yaml
tunnel: <TUNNEL ID>
credentials-file: /root/.cloudflared/<TUNNEL ID>.json
ingress:
  - hostname: api.example.com
    path: ^/(management\.html|v0/management|v8/management|v0/resource)(/|$)
    service: http_status:404
  - hostname: api.example.com
    path: ^/user(/|$)
    service: http://127.0.0.1:8788
  - hostname: api.example.com
    path: ^/v1/embeddings$
    service: http://127.0.0.1:8788
  - hostname: api.example.com
    path: ^/v[12]/rerank$
    service: http://127.0.0.1:8788
  - hostname: api.example.com
    path: ^/v1/systemone$
    service: http://127.0.0.1:8788
  - hostname: api.example.com
    path: ^(/v1(alpha|beta))?/ws/google\.ai\.generativelanguage\.
    service: http://127.0.0.1:8788
  - hostname: api.example.com
    service: http://127.0.0.1:8317
  - service: http_status:404
```

Install the service only after this file exists, because the install command reads it:

```bash
sudo cloudflared service install
sudo systemctl restart cloudflared
```

### Domain pointed straight at the IP (Caddy or nginx)

Create a DNS A record that points to the server IP, and open only ports 80 and 443. Do not expose 8317
or 8788 directly. The samples below call CPA over HTTP on the same machine. If CPA has its own HTTPS
turned on (`server.tls.enable`, or `tls.enable` in the old layout), change `http://127.0.0.1:8317` to
`https://` and have the proxy skip the name check on the certificate. If CPA listens on one specific
address only (`server.host`, or `host` in the old layout), replace `127.0.0.1:8317` with that address;
the sample on the admin page already has it filled in.

```caddyfile
api.example.com {
	@admin path /management.html /v0/management* /v8/management* /v0/resource*
	handle @admin {
		respond 404
	}
	@portal path /user /user/* /v1/embeddings /v1/rerank /v2/rerank /v1/systemone /ws/google.ai.generativelanguage.* /v1alpha/ws/* /v1beta/ws/*
	handle @portal {
		reverse_proxy 127.0.0.1:8788
	}
	handle {
		reverse_proxy 127.0.0.1:8317 {
			flush_interval -1
		}
	}
}
```

With nginx, three settings are required: `proxy_buffering off` so streamed answers are not held
back, `client_max_body_size 64m` so requests over 1 MB (long context, images) do not get a 413, and
`Upgrade`/`Connection` in the Gemini Live block for the WebSocket upgrade. The full sample is on the
admin page. After loading it, run `sudo certbot --nginx -d api.example.com` to get HTTPS.

### Once you have a domain

1. Keep `portal_listen` at the default `127.0.0.1:8788` so the customer portal port is not
   exposed. If it is set to something else, change it and restart CPA. **CPA in Docker is
   different**: keep `portal_listen: ":8788"` and block outside access with
   `-p 127.0.0.1:8788:8788`, because `127.0.0.1` here means inside the container and the
   published port would not reach the portal.
2. **System · Customer portal**: choose **Custom domain**, enter
   `https://api.example.com` and click **Save publishing method**.
3. **System · Settings**: set *Real IP header* to `Cf-Connecting-Ip` with
   Cloudflare, `X-Forwarded-For` with Caddy, or `X-Real-Ip` with nginx. Without it,
   the IP lists on keys block everyone and the sign-in limit counts the wrong person.

### Quick tunnel (for testing only)

In **System · Customer portal**, choose **Cloudflare Quick Tunnel** to have the plugin run
`cloudflared` itself and get a `trycloudflare.com` address. It has three limits:

- `cloudflared` must **already be installed** on the machine that runs CPA (inside the container if
  CPA runs in Docker); the plugin does not download it. The admin page says whether the machine has it.
- The address **changes** every time the tunnel is turned on again, so links already sent to
  customers stop working.
- It **publishes only the customer portal**, `/v1/embeddings`, `/v1/rerank`, `/v2/rerank`,
  `/v1/systemone` and Gemini Live. It does not publish the chat API.

### Internal network only

Set `portal_listen: ":8788"` in the plugin configuration, because by default this port listens only
on the machine itself. Customers on the same network call `http://<server IP>:8317/v1`. Embeddings
are then at `http://<server IP>:8788/v1/embeddings`, Rerank at
`http://<server IP>:8788/v1/rerank` (or `/v2/rerank`), Decision at
`http://<server IP>:8788/v1/systemone`, and Gemini Live at
`ws://<server IP>:8788/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent`.

### Data size

Details of each call are kept for 90 days and then deleted. Balances, used quota and all-time totals stay the same. Change
this in **System · Settings · Keep history**: 30 days at least, 0 keeps everything forever. The cleanup runs every 30
minutes, the first time 30 minutes after CPA starts.

The `mkp.db` file does not shrink after a cleanup: the free space is reused for new data, so the file stops growing at some
size. Backups only contain the data that is left.

### Updating and rolling back

**Before updating**, create a backup in **System · Backup** and store it on another
machine.

Updating from CPA's plugin store (the `store-sources` line in section 1) does not need a CPA restart:
the old version releases the customer portal port and the data file to the new one. Requests running at
that exact moment still finish but are not charged, and customers who call during the roughly one second
between the two versions get a 401 (up to five seconds if there are long connections on the customer
portal). **The exception is updating from version 1.3.0 or earlier: restart CPA right after that
update.** Those versions do not know how to hand over, so the customer portal keeps running the old code.

**When rolling back to an older version**, mind the data file: an old version cannot open a file whose
schema the new version has upgraded. Before each upgrade, the plugin saves an untouched copy of the old
file as `mkp.db.truoc-v<old schema version>` next to the data file and writes the path to CPA's log. If a
copy for the same schema version already exists, that one is renamed to `….cu`. If the disk does not have
enough space, the log says that the copy could not be made. To roll back:

1. Stop CPA. In the plugin folder, delete every `manager-key-pro*.so` file (`.dylib` on macOS,
   `.dll` on Windows), then put the old version's library there under the name `manager-key-pro.so`. If
   you ever installed or updated from CPA's plugin store, also delete the `store:` block under
   `plugins.configs.manager-key-pro` in `config.yaml`. The store puts the version number in the file
   name and pins that number in this block. If the new file is still there, CPA keeps loading the new
   version and deletes the old file. If the pin is still there, CPA loads no version at all.
2. Move `mkp.db` to a safe place, delete `mkp.db-wal` and `mkp.db-shm`, then rename
   `mkp.db.truoc-v<old schema version>` to `mkp.db`.
3. Start CPA. Everything written after the schema upgrade stays in the file you just put away.
4. Open the admin page and check that the version number on **Overview** is the old version before
   you let customers back in.

If the new version did not upgrade the schema, skip step 2. Once everything runs well, you can delete
the `truoc-v…` file.

## 4. Combos

A combo is one name that points to several models. Customers call that name like any model. When the first model fails or
runs out of quota, MKP moves on to the next one and puts the failed model on cooldown.

Open **Pricing · Combo**, click **Create combo**, give it a name and put the models in the order you want. It can be called as soon
as it is saved.

- **MKP moves to the next model** when a model answers 401, 402, 403, 404, 408, 429 or any status from 500, when the
  connection drops, or when no source is left. A bad request (400, 409, 413, 422) is returned at once, because every model
  would answer the same.
- **Once the customer has received text, there is no switching**: a stream that breaks ends with an error.
- **If every model fails**, the customer gets 503. If every model is on cooldown, the customer gets 429.
- **Billing** follows the model that answered, once per request.
- **The allowed models** of keys and plans check the combo name. Allowing `combo-a` is enough; the models inside do not
  need to be listed.
- **Provider and credential limits** of the key and the plan still apply to each model inside.
- In the model lists of Codex, Claude Code and Gemini, a new combo shows up after the next time CPA reloads its config.

### Moving from the Model Router plugin

1. On the Combo tab, click **Import from Model Router**, look at the preview and choose the combos. They are created
   switched off, so Model Router keeps serving them.
2. Switch the combos on one by one. MKP takes over a name at once, and Model Router takes it back at once when you switch
   it off.
3. When all of them work, disable the Model Router plugin in CPA at a moment with no traffic: CPA cuts the requests it is
   still running.

To go back to an MKP version without combos, enable Model Router again first.

## 5. Embeddings

CPA has no `/v1/embeddings` endpoint (checked up to version 8.0.29). MKP serves it
on the customer portal port, using **the credentials declared in CPA's own
`config.yaml`**, and charges with the same keys, plans, prices and multipliers as
any other request.

**To add an embedding model**, declare it in CPA's credential block, like any
other model:

```yaml
gemini-api-key:
  - api-key: AIza...
    models:
      - name: gemini-embedding-2      # name sent to the provider
        alias: gemini-embedding-2     # name customers call; if empty, customers call it by name
openai-compatibility:
  - name: jina
    base-url: https://api.jina.ai/v1
    api-key-entries:
      - api-key: jina_...
    models:
      - name: jina-embeddings-v3
```

`alias` is the name customers call, not a display name; set the display name with
`display-name`. If an alias contains a space, customers must send that exact string.

Each time the catalog is refreshed, MKP rescans `config.yaml`, recognizes embedding
models (by name, by the model type litellm declares, or because the operator marked
them by hand on the **Extra APIs** page, *Embeddings* tab) and sends a short test call. A model is
usable as soon as a test call returns a vector. A model that fails because of its key is retried
after half an hour or more; one that fails for another reason is retried once a day.

| Credential block | Protocol MKP uses |
|---|---|
| `gemini-api-key`, `interactions-api-key` | Gemini `batchEmbedContents` (up to 100 texts at a time, MKP splits batches itself) |
| `openai-compatibility`, `codex-api-key`, `xai-api-key` | OpenAI `/embeddings`, body forwarded unchanged |
| `claude-api-key` | OpenAI `/embeddings` on the block's base-url; works only if that gateway has this endpoint |
| `vertex-api-key` | not supported yet |
| OAuth credential (auth file) | none: those providers have no embeddings API |

Customers call it in the OpenAI format:

```bash
curl https://api.example.com/v1/embeddings \
  -H "Authorization: Bearer <key issued by MKP>" \
  -H "Content-Type: application/json" \
  -d '{"model": "gemini-embedding-2", "input": ["hello", "goodbye"]}'
```

**MKP's own sources.** If a provider is not in CPA, add it directly on the
**Extra APIs** page, *Embeddings* tab, *MKP’s own sources* section: name, protocol (OpenAI `/embeddings`
or Gemini), base URL, key, proxy, and a model table like CPA's. Each row has the name sent
to the provider and an optional alias, which is the name customers call. The key is encrypted with the
plugin's `encryption_key` and never shown again, and `mkpctl rotate-secret`
re-encrypts this key too. Each source is a credential of the `mkp-embed` provider
in the catalog, so pinning credentials to keys, pinning them in plans, price multipliers and logs all
work with it. MKP's own sources keep working when MKP cannot find CPA's `config.yaml`
or when that file is broken; keys already read from `config.yaml` before that keep working too.

`dimensions` and `encoding_format: base64` work with every protocol. If a provider
does not report token counts (Google's OpenAI-compatible endpoint is one measured
example), MKP estimates them from the request length, and the settlement line says it is an estimate.

## 6. Gemini Live

CPA has no Gemini Live `BidiGenerateContent` WebSocket endpoint (checked up to
version 8.0.58): customers who call it get a 404. MKP serves it on the customer portal port,
using **the `gemini-api-key` blocks in CPA's own `config.yaml`**, at the same path
Google uses:

```
wss://api.example.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent
```

MKP also accepts the `v1alpha` form and the form with a version prefix (`/v1beta/ws/…`) that Gemini
libraries build when the base URL ends in `/v1beta`. Any Gemini library works: change the base URL to
your domain and use a key issued by MKP, sent in the `x-goog-api-key` header or the `?key=` parameter.
Ephemeral tokens (`access_token`) are not supported yet.

```python
from google import genai

client = genai.Client(api_key="<key issued by MKP>",
                      http_options={"base_url": "https://api.example.com"})
config = {"response_modalities": ["AUDIO"], "output_audio_transcription": {}}
async with client.aio.live.connect(model="gemini-3.8-live", config=config) as session:
    ...
```

**To add a Live model**, declare it in the `gemini-api-key` block, like any model:

```yaml
gemini-api-key:
  - api-key: AIza...
    models:
      - name: gemini-3.8-live
        alias: Gemini 3.8 Live
```

Customers can call it by the alias or by Google's name (`gemini-3.8-live`); MKP maps it to the
alias, because CPA's model list has only aliases. OAuth credentials and Vertex blocks
do not have this endpoint. Live models return audio only: if you ask for `TEXT`, Google closes the
session with code 1007. To get text, turn on `output_audio_transcription`.

**Charging per turn.** Each question-and-answer turn in a session is one request. The first turn goes
through the admission check as soon as the customer sends `setup` (before MKP connects to Google). Each
later turn goes through it when the customer sends the first content of that turn, and is settled with
the `usageMetadata` Google reports when the turn ends. When quota or balance runs out, the session is
closed with code 1008 before that content reaches Google, so a long session overspends by at most one
turn. Google counts the whole session context again on every turn, so later turns usually have more
input tokens than earlier ones. A plan measured in calls deducts one call for each turn.

**Audio prices.** The price list has one input price and one output price per model, so audio
tokens are charged at that price. Google charges more for audio than for text (the litellm price source
lists `gemini-3.8-live` at 0.75 in / 4.5 out for text and 3 in / 12 out for audio, in USD per million
tokens). To charge at the audio rate, set your own price for the model in **Pricing**. The note on each
settlement line has the token count per modality (`TEXT`, `AUDIO`).

The **Extra APIs** page, *Gemini Live* tab, shows the address for customers, the Live models
declared in `config.yaml` and the open sessions. Restarting CPA closes every session
with code 1012; the turn in progress at that moment is not charged.

## 7. Decision (System One)

**Decision** models (Jev by TypeSafe AI, Gemini Decision 1, the decision models of
Baseten, Perplexity, Microsoft and others) do not generate text: the customer sends a state (`state`)
and typed questions (`questions`), and the model returns a value and a probability for each question.
This is not a chat completions call, and CPA has no endpoint for it (searched in the
8.1.2 source code). MKP serves `POST /v1/systemone` on the customer portal
port, in TypeSafe's exact format ([official OpenAPI](https://api.typesafe.ai/openapi.json)):

```bash
curl https://api.example.com/v1/systemone \
  -H "Authorization: Bearer <key issued by MKP>" \
  -H "Content-Type: application/json" \
  -d '{"model": "jev-1.13-free",
       "state": "The order arrived three days late and the customer wants a refund right away.",
       "questions": {
         "urgent": {"type": "noul", "instructions": "Does this request need urgent handling?"},
         "team": {"type": "choice", "instructions": "Which team should take it?",
                  "criteria": {"refund": "Refunds and exchanges", "shipping": "Late delivery"}},
         "frustration": {"type": "score", "instructions": "How frustrated is the customer?",
                         "criteria": ["Calm", "Annoyed", "Very angry"]}}}'
```

There are three question types: `noul` (yes/no, optional `criteria` `{"true":…, "false":…}`),
`choice` (**`criteria` is an object** of option name → description, 1–255 entries) and `score`
(**`criteria` is an array** that describes each level, 1–10 levels, the first level is 0). Responses keep
the provider's format (`answers` keyed by question ID, `usage.input_tokens`,
`usage.output_tokens`), except for provider-specific fields, which are removed: `usage.cost`,
`usage.cost_details`, `usage.is_byok`, `usage.opencode`, `provider`, `id`,
`provider_metadata`, `meta`.

### Request body as in the official SDK

The endpoint accepts exactly what TypeSafe's official API accepts, so customers only change
`TYPESAFE_BASE_URL` to the plugin's address:

- **Compressed body:** `Content-Encoding: zstd`, `gzip` or `x-gzip`, exactly one layer, with a
  zstd window of at most 8 MiB. The official SDK compresses every body of 1,024 bytes or more with zstd
  (Node with `zstdCompress`, Python 3.14 or the `typesafe-sdk[zstd]` extra) and does not fall back to an
  uncompressed body on error. Any other encoding, or two layers, returns 415; a corrupt compressed body
  returns 400.
- **Images:** a `multipart/form-data` body (the first part, named `request`, is JSON; the parts after it
  are images, and assets refer to them with `part`), which is how the SDK sends every image, or
  `data_base64` in the JSON. A multipart body is sent on to the provider as multipart.
- **Body cap:** 32 MiB, applied to both the compressed and the decompressed body, as TypeSafe does.
- **Feature headers:** `TypeSafe-Danger-Zone-Images: true` (images, `box` questions) and
  `TypeSafe-Danger-Zone-Long-Context: true` (262k context) are forwarded. The SDK does not set them
  itself; customers add them through `defaultHeaders`/`headers`.
- **Request ID:** responses and errors after the admission check carry `X-TypeSafe-Request-Id`
  with MKP's request ID; the SDK reads it into `requestId`.

### Sources and automatic endpoint detection

Sources are declared on the **Extra APIs** page, *Decision* tab: name, **base address** (same as
`TYPESAFE_BASE_URL` in the SDK), model list, and key. The key is either borrowed from a
credential in CPA's `config.yaml` (read on every call, not stored in MKP;
the block's proxy and headers come with it, except headers whose value starts with `$`) or
your own key, encrypted with `encryption_key` (`mkpctl rotate-secret` re-encrypts this key
too).

If the base address is empty, a source that borrows a key calls **the borrowed key's address** (for a
Gemini key that is `https://generativelanguage.googleapis.com`, path
`/v1beta/decisions`) and sends the key only the way that provider expects (`x-goog-api-key`).
A source with its own key uses `https://api.typesafe.ai`. One source can only borrow keys
from one provider. This rule applies to all four extra APIs.

**Cloudflare Workers AI:** choose *Cloudflare Workers AI* in the Provider field. Each
API token belongs to one account, so the **Account ID** (32 characters, in Workers & Pages →
Account Details of the account that owns the token) is entered on **each key row**. One source
can hold tokens from several accounts, and each token calls
`https://api.cloudflare.com/client/v4/accounts/<its Account ID>/ai`. The source's Base URL
is a read-only template. When you borrow Cloudflare keys from CPA's `config.yaml`,
blocks with different Account IDs still count as one provider and can be borrowed together. Clef models
(`@cf/cloudflare/clef`, `clef-flash`, `clef-omni`) use `/ai/run/<model>`, and
`typesafe/jev` uses `/ai/run`. In the Embeddings tab, Cloudflare is called at
`.../ai/v1/embeddings` in the OpenAI format. In the Rerank tab, the reranker
`@cf/baai/bge-reranker-base` uses `.../ai/run/<model>` (body `{query, contexts}`);
Workers AI does not report token counts, so rerank calls are settled on an estimate. When you borrow a
Cloudflare key from a source in another tab, MKP switches the base between `.../ai` and `.../ai/v1`
to match the API type.

**Cohere:** the same Cohere key works for both Rerank (`/v2/rerank`) and
Embeddings (the OpenAI-compatible endpoint `/compatibility/v1/embeddings`, where Cohere reports
full token counts). A key already added to a Rerank source can be borrowed in the Embeddings tab.

**Keys tied to one account or server:** where a provider's keys belong to a particular account or
server, each key carries its own address. Cloudflare: the *Account ID* column (required).
Microsoft Foundry, TEI, OpenAI compatible and *Other*: the *Own address* column (empty
means the source's Base URL), so one source can hold keys for several resources or
several servers. Providers with a shared address (Gemini, Cohere, Voyage, Jina, OpenAI,
TypeSafe, ScaleDown) do not have this column. When you fetch the model list with a key you just typed,
the request goes to that key's own address.

**Key check after saving:** after you save a source, the page checks each of its enabled own
keys with the provider (using the model list endpoint, so no model call is spent). Rejected keys
appear in a separate dialog with the provider's response; the *Edit source* button reopens
the form. Borrowed keys are not checked here (they belong to another source or credential).
Cloudflare: saving is refused if the API key field of an enabled key contains that key's own
Account ID.

**Provider list:** all four tabs show the same list. A provider that does not have the tab's API type
is grayed out with the reason (for example "Cohere (no Gemini Live)"); key groups that cannot
be used in that tab are also grayed out in the key borrowing tree instead of being hidden.

| Provider | Embeddings | Rerank | Gemini Live | Decision |
|---|---|---|---|---|
| Google Gemini | yes | no | yes | yes |
| Cohere | yes | yes | no | no |
| Voyage AI, Jina AI | yes | yes | no | no |
| OpenAI | yes | no | no | yes |
| Cloudflare Workers AI | yes | yes | no | yes |
| TypeSafe, ScaleDown, Microsoft Foundry | no | no | no | yes |
| TEI (self-hosted) | no | yes | no | no |
| OpenAI compatible | yes | yes | no | yes |

The operator does not declare the endpoint to call. MKP **tries the known endpoints one by one and
saves the one that works** for that source. An endpoint is three things: the address, the body format and
the header that carries the key. Customers always send and always receive the System One format; the
plugin translates in both directions for providers that use another format.

- **Calling:**

  | Endpoint | Body format | Providers |
  |---|---|---|
  | `<base>/v1/systemone` | System One | TypeSafe, OpenRouter, Vercel, Venice, DigitalOcean, Baseten, Databricks, eu/jev, Microsoft Foundry (base `<resource>/providers/microsoft`) |
  | `<base>/systemone` | System One | base that already includes `/v1` |
  | `<base>/v1/decisions`, `<base>/decisions` | System One, then OpenAI | AI/ML API; OpenAI Decisions |
  | `<base>/decisions` | Google | base that already includes `/v1beta` |
  | `<base>/v1/scaledown` | System One | ScaleDown |
  | `<base>/v1beta/decisions` | Google | Gemini Decisions |
  | `<base>/run` | Cloudflare (`{"model","input"}`) | Workers AI, third-party models (`typesafe/jev`) |
  | `<base>/run/<model>` | System One, short name | Workers AI, Cloudflare's own models (`@cf/cloudflare/clef`) |

  Key headers are tried in this order: `Authorization: Bearer`, `api-key` (Microsoft
  Foundry), `x-api-key` (ScaleDown), `x-goog-api-key` (Google).
- **Detection rules:** 404, 405, 400 and 422 mean "not this endpoint or not this format", so the next
  candidate is tried. 401 and 403 mean "not this key header", so the next header is tried on the same
  endpoint. If every header is rejected, detection stops because the key is wrong, unless an earlier
  endpoint already accepted the key, in which case it continues. A response with `answers`
  confirms the endpoint. 402, 429, 5xx or a failed connection are errors of the source:
  detection stops and saves the endpoint with the status "no answers returned yet". Real customer calls
  use the confirmed endpoint; if the source has none yet, that call runs the detection. The *Test*
  button always detects again from the start and lists each attempt (endpoint, format, key header, HTTP
  code).
- **Format translation:**
  - *Cloudflare:* the body is wrapped as `{"model","input":{state, questions, assets}}`, and the
    `{"result":…}` envelope is removed if present; the customer's multipart images are converted to
    `data_base64`.
  - *Google:* `state` becomes `input` (an object becomes a JSON string, as Google's documentation
    says), and noul criteria `{true,false}` become
    `{true_description,false_description}`; the usage fields `total_input_tokens` /
    `total_output_tokens` become `input_tokens` / `output_tokens`.
  - *OpenAI:* questions become an array with `name`; noul becomes `predicate` (the true/false
    criteria are added to the question text because predicate has no criteria field), choice becomes
    `choices[{value,description}]`, score becomes `levels[{label}]`; an object state
    is sent as an `input_json` part. Responses are converted back, and the score legend is taken
    from the criteria in the request itself. An OpenAI `refusal` returns 422 to the customer with
    the name of the refused question, and is not charged.
  - Google and OpenAI cannot carry images (`assets`) or `box` questions: the plugin skips that source
    and tries another one. If no source can carry them, the customer gets a 400 that states the reason.
- **Listing models** (the *Fetch models* button): `<base>/v1/models`, with the variants
  `?output_modalities=decisions` and `?type=decision`, `<base>/models`, and the bases
  without the trailing `/v1` or without the `systemone` segment. A list in TypeSafe's format
  (`{"models":[{"name":…}]}`) or one that marks decision models is accepted at once;
  a list with no marks is used only when no other endpoint is left, and then it is shown
  in full. If no list can be fetched, the form shows each endpoint tried with its HTTP code and error
  message.
- Changing a source's base address discards the saved endpoints and runs detection again.

Measured on 2026-11-24 with this code (public lists, no key):

| Provider | Base address | Result |
|---|---|---|
| TypeSafe (official) | `https://api.typesafe.ai` | needs a key: without one it returns 403, and the reason is reported correctly; list format per the official OpenAPI |
| OpenRouter | `https://openrouter.ai/api` | 45 decision models (`?output_modalities=decisions`; the default list of 476 models has no decision models) |
| Vercel AI Gateway | `https://ai-gateway.vercel.sh/typesafe` | TypeSafe format, 26 models |
| Venice | `https://api.venice.ai/api` | 2 models (`?type=decision`) |
| AI/ML API | `https://api.aimlapi.com` | 12 of 1,529 models; called at `/v1/decisions` |
| OpenCode | `https://opencode.ai/inference/systemone` | 5 of 105 models; a test call to `jev-1.13-free` returns `answers` |

Microsoft Foundry, ScaleDown, Cloudflare, Google and OpenAI have only been checked against mock servers
built from the examples in each provider's official documentation, not with real calls (no
key). Measured without a key on 2026-11-24: Cloudflare returns 404 "No route for that URI"
for a path that does not exist and 401 for `/ai/run`, `/ai/run/@cf/…` and `/ai/v1/…`.
Microsoft, OpenAI and ScaleDown have no list that marks decision models:
type the model name in the Model field.

Decision model markers recognized so far: `api.systemone` and `type: decision` (OpenCode),
`architecture.output_modalities: ["decisions"]` (OpenRouter), `type: evaluation`
(Vercel), `type: decision` (Venice), `type: internal/decisions` (AI/ML API), and IDs that start
with `decision-models/` (Baseten). DigitalOcean, Databricks, Baseten and eu/jev
are called at `/v1/systemone` according to their documentation, but this has not been measured (a key is
needed).

**Charging** follows the `usage` the provider reports, at the model's price in **Pricing**.
A model with no price is served free, as with any other model; the model list
in the form marks such models "No price, served free". Provider model names often differ
from the names in the litellm price source (`jev-1.14` at OpenCode and `typesafe/jev-1.14` at
OpenRouter, against `typesafe/jev-1.14.0`), so you need to set a price or an alias.

**Errors.** For errors in the request itself (400, 422), the customer gets the provider's reason
unchanged, including TypeSafe's `{"detail":…}` format; no other source is tried. For errors
of the source (401, 402, 403, 429, 5xx), MKP rests that source and tries another one;
the customer only gets the error code, and every link in the error message is removed before it is logged.

### Not done yet

- **A decision model list for customers** (`GET /v1/models` or a separate base
  such as `/typesafe/v1/models`): each provider lists models in its own way, and there is no common
  standard yet. This waits for a common standard; customers call models by name at `/v1/systemone`.
