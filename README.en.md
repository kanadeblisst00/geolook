# GeoLook

[简体中文](README.md) | English | [日本語](README.ja.md)

GeoLook is a self-hosted tool for generative engine optimization (GEO). It tracks how often AI answers mention your brand, compares those mentions with competitors and shows which pages the answers cite.

Suppose you sell project management software. Ask several engines “Which tools support offline editing?” If your product supports it but rarely appears in the answers, inspect the cited pages and check whether your own site explains the feature clearly. Update the page, then repeat the question to see what changed.

![GeoLook dashboard showing brand visibility across AI engines](docs/screenshots-en/overview.png)

## Start locally

You need Git, Docker with Compose v2, and OpenSSL. Compose runs the Go application and PostgreSQL together.

```sh
git clone https://github.com/kanadeblisst00/geolook.git
cd geolook
cp .env.example .env
openssl rand -hex 32
openssl rand -hex 32
```

Edit `.env`. Set `GEOLOOK_DB_PASSWORD` to the first generated value and `GEOLOOK_TOKEN` to the second. Keep both private. You will use only the second value to sign in.

```sh
docker compose up -d --build
docker compose exec app geolook db status
```

Open [the dashboard](http://127.0.0.1:8765) and enter your `GEOLOOK_TOKEN`. If the app is still starting, check `docker compose logs app`. Use `docker compose down` to stop the services and keep the data volumes.

## Run your first audit

1. Enter a site you have permission to crawl, choose a target market and select **Create & auto-bootstrap**. You can continue without a model API key.
2. Open **Site Audit** to check page accessibility, crawl rules and structured data. Review **Brand Facts** and **Questions**. Add missing facts and a few questions a buyer might ask.
3. Collect answers using one of the methods below. Open **Overview** to compare mentions and citations. Check the original answers before drawing conclusions.
4. Use **Action Plan** to prioritize changes. Review generated assets such as JSON-LD and `llms.txt` before publishing. After deploying changes, run **Verification** and repeat the sampling.

| Sampling method | How to use it |
| --- | --- |
| Manual, no API key | In **Reports & Delivery**, export a sampling sheet. Paste each full answer into its `answer` block and import the completed sheet. |
| Model API | In **Settings**, add a provider key for your target market and run a sampling job. Start with a small set of questions. Providers may charge for requests. |

A site audit alone cannot measure AI visibility. Results depend on the questions, engine, date and sampling method. API responses can differ from answers in a consumer app. Keep these conditions consistent when comparing runs.

## Use the CLI

To audit up to five pages without model calls, replace the sample URL with your own. The last command copies the diagnosis, recommendations and execution plan to your computer.

```sh
docker compose exec app geolook new --url https://example.com --slug demo --market global --max-pages 5 --skip-llm --no-sample
docker compose exec app geolook status --slug demo
docker compose cp app:/app/work/demo/deliverables ./demo-reports
```

Run `docker compose exec app geolook --help` for all commands. Some CLI messages and generated reports are in Chinese.

## Deployment and license

See the [deployment guide](docs/deployment.md) for configuration and the Gitea build workflows. Protect database backups and generated reports as private project data.

This project builds on [aigclink/geolook](https://github.com/aigclink/geolook) and is available under the [MIT License](LICENSE).
