# 開発ガイド

本ドキュメントでは、`anim-runner` のビルド・テスト・コントリビューションおよびリリース運用に必要な手順をまとめます。

---

## 1. 必要なツール

| ツール | バージョン / 要件 | 用途 |
| :--- | :--- | :--- |
| Go | `go.mod` に準拠（現在 `1.27.5`） | ビルド・テスト |
| GNU Make | 任意 | 開発タスク実行 |
| C コンパイラ（`gcc` 等） | Race Detector 対応環境 | `go test -race` の実行 |
| `golangci-lint` | `v2.16.0`（v2 スキーマ） | 静的解析 |
| Git | 任意 | ソース管理 |

> **WSL2 環境で開発する場合の注意**  
> リポジトリは WSL2 の Linux ファイルシステム配下（例: `~/projects/anim-runner`）に配置してください。`/mnt/c/...` 配下は I/O 性能やファイルパーミッション・改行コードの問題が発生しやすいため非推奨です。

### `golangci-lint` のセットアップ

`.golangci.yml` は **golangci-lint v2 スキーマ（`version: "2"`）** を採用しており、CI（`.github/workflows/ci.yml`）では `v2.16.0` を使用しています。ローカルも同一バージョンを揃えてください。

```bash
curl -sSfL https://golangci-lint.run/install.sh | sh -s -- -b "$(go env GOPATH)/bin" v2.16.0
golangci-lint --version
golangci-lint config verify
```

---

## 2. Makefile タスク

よく使う開発コマンドは `Makefile` に定義しています。

| コマンド | 内容 |
| :--- | :--- |
| `make build` | `./cmd/anim-runner` を `bin/anim-runner` にビルド |
| `make build-cross` | `linux` / `darwin` / `windows`（`amd64` / `arm64`）の 6 ターゲットクロスビルド検証 |
| `make test` | `go test ./...` でユニットテストを実行 |
| `make test-race` | `go test -race ./...` でデータ競合検出付きテストを実行 |
| `make lint` | `golangci-lint run` で静的解析を実行 |
| `make fmt` | `gofmt -w .` で全 Go ファイルをフォーマット |
| `make check` | `gofmt` 差分チェック → `go vet ./...` → `make test` → `make lint` |
| `make clean` | `bin/` およびカバレッジ生成物を削除 |

---

## 3. ディレクトリ構成

```text
anim-runner/
├── .github/
│   ├── ISSUE_TEMPLATE/
│   │   ├── bug_report.yml          # バグ報告テンプレート（日英併記）
│   │   ├── feature_request.yml     # 機能要望テンプレート（日英併記）
│   │   └── config.yml              # Issue テンプレート設定
│   ├── dependabot.yml              # Go モジュール・GitHub Actions の定期更新（Dependabot）
│   └── workflows/
│       ├── ci.yml                  # GitHub Actions CI（fmt / vet / test -race / lint / govulncheck / build / cross-build / goreleaser check）
│       ├── codeql.yml              # GitHub CodeQL 静的セキュリティ解析（Security > Code scanning 連携）
│       └── release.yml             # タグ Push 時の GoReleaser 自動リリース（Homebrew / Scoop 連携対応）
├── assets/
│   ├── LICENSE                     # 同梱 GIF アセット専用ライセンス（CC BY-NC-ND 4.0）
│   ├── embed.go                    # //go:embed によるデフォルト GIF 同梱
│   ├── default_running.gif         # デフォルト GIF（実行中）
│   ├── default_long_running.gif    # デフォルト GIF（長時間実行中）
│   ├── default_success.gif         # デフォルト GIF（成功時）
│   └── default_failure.gif         # デフォルト GIF（失敗時）
├── cmd/
│   └── anim-runner/
│       ├── main.go                 # CLI エントリポイント（単発実行 / init bash|zsh|powershell / --hook / --version）
│       ├── doctor.go               # `anim-runner doctor` サブコマンド（端末・レンダラー・通知・設定診断）
│       ├── preview.go              # `anim-runner preview` サブコマンド
│       ├── signal_unix.go          # Unix 向けシグナル再送出・プレビュー端末監視
│       ├── signal_windows.go       # Windows 向けプレビュー端末リサイズ監視
│       └── signal_other.go         # その他プラットフォーム向けスタブ実装
├── internal/
│   ├── animation/                  # GIF デコード・入力境界/Bomb 検証・Disposal 合成・リサイズ
│   ├── config/                     # XDG 準拠 config.toml ロード・入力境界検証・コマンド/サブコマンドマッチング
│   ├── renderer/                   # マルチレンダラー（halfblock / sixel / kitty）プリベイク・レイアウト
│   ├── runner/                     # Managed Mode（Unix PTY / Windows ConPTY）と Passthrough Mode の実行・シグナル制御
│   ├── shell/                      # bash / zsh / PowerShell 透過シェルフック生成
│   ├── state/                      # 実行ステート・表示時間管理・ステータステキスト無害化・ログキーワード検知（LogMatcher）
│   └── terminal/                   # TTY 判定・DA1 端末問い合わせ・下部固定描画領域（FooterRegion）・オプトイン通知・端末復旧ガード
├── docs/
│   ├── architecture/
│   │   └── specification.md        # 要件定義・設計仕様書（v2.2）
│   ├── assets/
│   │   └── demo.gif                # README 用動作デモ GIF（CC BY-NC-ND 4.0）
│   ├── config.example.toml         # config.toml の設定テンプレート
│   └── development.md              # 開発ガイド（本ファイル）
├── .gitattributes                  # 改行コード（LF）統一設定
├── .gitignore                      # Git 除外設定
├── .golangci.yml                   # golangci-lint (v2) 設定
├── .goreleaser.yaml                # クロスコンパイル・リリースアーカイブ設定（GoReleaser v2）
├── AGENTS.md                       # 設計・テスト・Git 運用ルール
├── CONTRIBUTING.md                 # コントリビューションガイド（日英併記）
├── LICENSE                         # MIT License（ソースコード）
├── Makefile                        # 開発用タスク定義
├── README.md
├── README.en.md                    # 英語版 README
├── SECURITY.md                     # セキュリティポリシー・非公開脆弱性報告案内（日英併記）
├── THIRD_PARTY_NOTICES             # 依存ライブラリのライセンス一覧
├── go.mod
└── go.sum
```

---

## 4. ブランチ・PR 運用

- デフォルトブランチは `main` です。
- 改行コードは `.gitattributes`（`* text=auto eol=lf`）により LF に統一しています。
- ブランチ運用は **軽量 GitHub Flow** を採用しています：
  - **GitHub Issue に紐づく変更**（ドキュメント修正や軽微な修正を含む）および **機能追加・中〜大きな改修** は、トピックブランチ（`feat/...` / `fix/...` / `docs/...` 等）を作成し、Pull Request 経由で CI・レビューを通過してから `main` へマージします。
  - Issue に紐づく PR の本文には `Closes #<Issue番号>` を記載し、マージによって Issue をクローズします。
  - **セキュリティ脆弱性修正の例外**: 悪用経路のある脆弱性の調査・修正は公開 Issue・公開ブランチ・公開 PR を作成せず、GitHub Security Advisories（Draft）の Temporary Private Fork で非公開に進めます（Temporary Private Fork では GitHub Actions が実行されないため、ローカルで `make check`・`make test-race`・`make build-cross` を必ず通過させます）。
- コミット・PR 作成前に必ず `make check` を通し、並行処理やクロスプラットフォームに関わる変更ではあわせて `make test-race`・`make build-cross` を実行してください。

---

## 5. GitHub Actions CI

`.github/workflows/ci.yml` により、`main` ブランチへの `push` およびすべての `pull_request` で以下が自動実行されます（`ubuntu-latest`）。

1. `gofmt -l .` によるフォーマット差分チェック
2. `go vet ./...`
3. `go test -race ./...`
4. `golangci/golangci-lint-action`（`v10.0.0`・コミット SHA ピン留め、`version: v2.16.0`）による静的解析
5. `govulncheck`（`golang.org/x/vuln/cmd/govulncheck@v1.11.0`）による標準ライブラリ・依存モジュールの既知脆弱性検査
6. `go build ./...`
7. 残り 5 ターゲット（`linux/arm64`、`darwin`/`windows` の `amd64`/`arm64`）向けクロスコンパイル検証
8. `goreleaser/goreleaser-action` による `.goreleaser.yaml` の構文・スキーマ検証（`goreleaser check`）

あわせて `.github/workflows/codeql.yml` により、`main` への Push・PR および週次スケジュールで GitHub CodeQL（Go）解析が実行され、結果はリポジトリの `Security > Code scanning` タブへ非公開で集約されます。

---

## 6. リリース手順（メンテナー向け）

`.goreleaser.yaml` と `.github/workflows/release.yml` により、`v*` タグの Push をトリガーに GitHub Releases が自動作成されます。

1. `main` ブランチで `make check`・`make test-race`・`make build-cross` が通ることを確認します。
2. タグ作成前に `cmd/anim-runner/main.go` のデフォルト `version` 変数（`-ldflags -X` 注入対象）をリリースバージョン（先頭の `v` を除いた `"X.Y.Z"` 形式）へ更新します。マイナーバージョンを更新する場合は `SECURITY.md` のサポート対象バージョン表もあわせて更新し、依存ライブラリを更新した場合は `THIRD_PARTY_NOTICES` も最新化したうえで `main` ブランチへ反映（コミット＆`git push origin main` または PR マージ後に最新 `main` を Pull）して CI 通過を確認します。
3. 最新 `main` の先頭コミットに対してセマンティックバージョンの注釈付きタグを作成し、Push します（例：`vX.Y.Z` を対象バージョンに置換）：
   ```bash
   git tag -a vX.Y.Z -m "Release vX.Y.Z"
   git push origin vX.Y.Z
   ```
4. GitHub Actions の `Release` ワークフローが `go test -race ./...` を通過したあと、6 ターゲットのアーカイブ（`LICENSE` / `assets/LICENSE` / `README.md` / `README.en.md` / `THIRD_PARTY_NOTICES` / `docs/config.example.toml` 同梱）と `checksums.txt` を公開します。

### Homebrew Tap / Scoop Bucket 自動更新の初回セットアップ

`.goreleaser.yaml` は GoReleaser v2 の `homebrew_casks`（macOS / Linux 向け）および `scoops`（Windows 向け）を設定済みです。リポジトリシークレットが未登録のあいだは `skip_upload` により自動でスキップされるため、通常の GitHub Releases 公開を妨げません。自動更新を有効化するには以下を実施します。

1. **配布用公開リポジトリを作成**:
   - Homebrew Tap: `138nono/homebrew-tap`（デフォルトブランチ `main`、Cask は `Casks/anim-runner.rb` へ自動生成）
   - Scoop Bucket: `138nono/scoop-bucket`（デフォルトブランチ `main`、マニフェストは `bucket/anim-runner.json` へ自動生成）
2. **Fine-grained Personal Access Token (PAT) を発行**:
   - 各配布用リポジトリに対して `Contents: Read and write` 権限を付与したトークンを作成します（1 つのトークンで両リポジトリを対象にしても、別々に発行しても構いません）。
3. **GitHub Actions Secrets へ登録**（`138nono/anim-runner` の Settings → Secrets and variables → Actions）:
   - `HOMEBREW_TAP_GITHUB_TOKEN`: `138nono/homebrew-tap` への書き込み用トークン
   - `SCOOP_BUCKET_GITHUB_TOKEN`: `138nono/scoop-bucket` への書き込み用トークン
4. 次回の安定版タグ（例: `v0.5.0`、プレリリースタグ除く）を Push すると、GoReleaser が各リポジトリへ Cask / Scoop マニフェストを自動コミットします。

---

## 7. 関連ドキュメント

- [セキュリティポリシー (`SECURITY.md`)](../SECURITY.md)
- [コントリビューションガイド (`CONTRIBUTING.md`)](../CONTRIBUTING.md)
- [要件定義・設計仕様書 (`docs/architecture/specification.md`)](architecture/specification.md)
- [設計・テスト・Git 運用ルール (`AGENTS.md`)](../AGENTS.md)
