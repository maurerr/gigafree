# Deploy gigafree on Fly.io

One always-on `shared-cpu-1x` / 256 MB machine in Frankfurt (`fra`),
a 1 GB volume for the gateway state, public HTTPS URL.
Within Fly's free-plan credit ($5/month usage with a card on file;
the machine is ~$2.19/month, volume ~$0.15/month).

## One-time setup

Install flyctl and log in:

```bash
curl -L https://fly.io/install.sh | sh
fly auth login
```

Create the app from this repo's `fly.toml` (rename if `gigafree-maurerr`
is taken), create the state volume, and set the API key as a secret
(never commit it):

```bash
fly launch --no-deploy --copy-config --region fra
fly volumes create gigafree_data --region fra --size 1
fly secrets set GIGAFREE_API_KEY="sk-$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')"
```

Save the key you generated — clients need it as
`Authorization: Bearer <key>`.

## Deploy

```bash
fly deploy
fly status
fly logs
```

First start can take ~30 s: gigafree registers/attests its install
with the gateway before listening (health check grace period is 40 s).

## Test

```bash
curl https://<app>.fly.dev/health
curl https://<app>.fly.dev/v1/models \
  -H "Authorization: Bearer $GIGAFREE_API_KEY"
curl https://<app>.fly.dev/v1/chat/completions \
  -H "Authorization: Bearer $GIGAFREE_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"ping"}]}'
```

OpenAI-compatible base URL for clients: `https://<app>.fly.dev/v1`.

## Notes

- **Always-on on purpose.** `auto_stop_machines = "off"` and
  `min_machines_running = 1`: a cold start re-registers with the
  gateway, which is slow and occasionally flaky.
- **State persists** in `/data/gateway` on the volume, so restarts
  reuse the install identity/token instead of re-registering.
- **Public endpoint.** Anyone with the API key can spend your gateway
  quota. Use a strong key, rotate it with `fly secrets set`, and
  consider putting Cloudflare Access or similar in front if you share
  the URL.
- **Memory.** 256 MB is plenty at idle; if `fly logs` shows OOM kills
  under load, `fly scale memory 512`.
- **Region.** `fra` is close to both Romania and the gateway peers;
  change `primary_region` and the volume region together if you move.
