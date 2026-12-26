# GeoLook

[简体中文](README.md) | [English](README.en.md) | 日本語

「少人数のチーム向けの会計ソフトは？」と聞いたとき、生成 AI は自社の製品を挙げるでしょうか。回答の根拠として、どのページを引用するでしょうか。

GeoLook は、こうした質問への回答を収集し、ブランドへの言及や引用元をエンジン別に比較する、セルフホスト型の生成エンジン最適化（GEO）ツールです。公式サイトの監査結果と照らし合わせて改善項目を決め、更新後に同じ質問で変化を追えます。

![GeoLook の概要画面](docs/screenshots-ja/overview.png)

## Docker Compose で起動する

Git、Docker Compose v2、OpenSSL を用意します。PostgreSQL も一緒に起動します。

```sh
git clone https://github.com/kanadeblisst00/geolook.git
cd geolook
cp .env.example .env
openssl rand -hex 32
openssl rand -hex 32
```

リポジトリ直下の `.env` を開き、1 回目の出力をデータベースのパスワード `GEOLOOK_DB_PASSWORD` に、2 回目の出力をログイン用の `GEOLOOK_TOKEN` に設定します。`.env` は共有したり Git に追加したりしないでください。

```sh
docker compose up -d --build
docker compose exec app geolook db status
```

データベースへの接続を確認したら、[http://127.0.0.1:8765](http://127.0.0.1:8765) を開き、`GEOLOOK_TOKEN` に設定した値を入力します。

## 最初の診断

1. 初回はブランドの登録画面が開きます。回答を自動で収集する場合は、先に「設定」で対象のエンジンの API キーを登録します。
2. 自分が管理するサイトの URL、ブランド名、対象市場を入力し、「作成して自動開始」を選びます。2 件目からは「設定」→「+ ブランド追加」で登録できます。
3. 「ブランドファクト」で製品名や価格を確認し、「質問バンク」で顧客が実際に使う表現に質問を直します。変更後は「設定」から再度サンプリングします。
4. 「エンジン」で回答と引用元を確認し、「アクションプラン」で修正するページを選びます。「レポートと納品」から診断結果、改善案、実行計画を開けます。

**API キーがなくても**サイト監査は実行できます。ブランド情報と質問は手動で入力してください。回答を手動で集める場合は `sample-sheet` で Markdown 形式の質問表を作成し、各 `answer` 欄に引用リンクを含む回答全文を貼り付けて `sample-import` で取り込みます。回答が集まるまでは、ブランドの言及率は判断できません。

## コマンドラインで使う

次の例では、`https://example.com` を監査したいサイトの URL に置き換えてください。初回は最大 5 ページを対象に、AI による情報抽出と回答収集を省いて診断します。

```sh
docker compose exec app geolook new --url https://example.com --slug demo --max-pages 5 --skip-llm --no-sample
docker compose exec app geolook status --slug demo
```

API キーを登録して質問を確認した後は、同じプロジェクトで各エンジンにつき最大 3 問を試せます。

```sh
docker compose exec app geolook autopilot --slug demo --limit 3
```

診断結果と 2 種類の計画書はコンテナ内の `/app/work/demo/deliverables/` に HTML と Markdown で保存されます。

## 数値の読み方とデータの扱い

- 言及率の集計では、質問文にブランド名が入っている回答を除きます。API と Web 版で回答が異なることがあるため、比較時は質問と収集方法をそろえてください。
- AI による情報抽出や回答収集では、サイトの本文や質問が外部サービスへ送られ、利用料が発生する場合があります。公開前に生成内容を確認してください。
- API キーを含む設定や収集結果は PostgreSQL に、レポートや生成ファイルは `/app/work` に保存されます。両方を保護し、バックアップしてください。

詳しい運用方法は[デプロイガイド（中国語）](docs/deployment.md)を参照してください。

このリポジトリは [aigclink/geolook](https://github.com/aigclink/geolook) をベースにしています。[MIT ライセンス](LICENSE)の下で公開しています。
