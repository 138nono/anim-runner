# 開発環境構築・運用ガイド

本ドキュメントでは、Windows 11 + WSL2 (Ubuntu) 環境で `anim-runner` を開発するための環境構築・ツール連携・日常運用の手順をまとめます。

---

## 1. WSL2 での開発環境構築

### 作業ディレクトリの方針
リポジトリは必ず **WSL2 の Linux ファイルシステム配下**（例：`/home/<user>/projects/anim-runner`）に配置してください。  
`/mnt/c/...` 配下は I/O 性能が著しく低下するうえ、ファイルパーミッションや改行コードの問題が発生しやすいため使用しません。

### 基本ビルドツールの導入
`Makefile` の実行と `go test -race ./...`（CGO / Race Detector）に必要な `make` と `gcc` を導入します。

```bash
sudo apt-get update
sudo apt-get install -y build-essential git curl
```

---

## 2. Go のインストール

Ubuntu 標準の `apt` パッケージは古いバージョンとなることが多いため、公式バイナリを `/usr/local/go` へ導入します（本リポジトリの `go.mod` に合わせたバージョン：`go1.27.4`）。

```bash
curl -LO https://go.dev/dl/go1.27.4.linux-amd64.tar.gz
sudo rm -rf /usr/local/go
sudo tar -C /usr/local -xzf go1.27.4.linux-amd64.tar.gz
rm go1.27.4.linux-amd64.tar.gz
```

`~/.bashrc`（または `~/.zshrc`）に以下を追記し、`PATH` を通します。

```bash
export PATH="/usr/local/go/bin:$(/usr/local/go/bin/go env GOPATH)/bin:$PATH"
```

反映と確認：

```bash
source ~/.bashrc
go version
```

---

## 3. `golangci-lint` のインストール

本リポジトリの `.golangci.yml` は **golangci-lint v2 スキーマ（`version: "2"`）** を採用しており、CI（`.github/workflows/ci.yml`）では `v2.15` 系を使用しています。ローカルも同一メジャー・マイナーバージョンを揃えてください。

```bash
curl -sSfL https://golangci-lint.run/install.sh | sh -s -- -b "$(go env GOPATH)/bin" v2.15.0
golangci-lint --version
```

設定ファイル自体のスキーマ検証は以下で実行できます：

```bash
golangci-lint config verify
```

---

## 4. VS Code との連携（Remote - WSL）

### 基本方針
- `.vscode/` は `.gitignore` で除外しており、個人のローカル設定はリポジトリへコミットしません。
- VS Code は Windows 側から起動し、**Remote - WSL** 拡張機能で WSL2 内の `/home/<user>/projects/anim-runner` を開いて作業します（WSL2 ターミナルから `code .` で開くのが確実です）。

### 推奨拡張機能（WSL 側にインストール）
- **Go**（`golang.go`）
- **Antigravity** / 必要な開発支援拡張機能

### 推奨設定例（VS Code の User / Remote WSL Settings）
VS Code のコマンドパレットから `Preferences: Open Remote Settings (WSL: Ubuntu) (JSON)` を開き、以下を目安に設定してください。

```json
{
  "go.formatTool": "gofmt",
  "go.useLanguageServer": true,
  "go.lintTool": "golangci-lint",
  "go.lintOnSave": "package",
  "go.testFlags": ["-v"],
  "editor.formatOnSave": true,
  "[go]": {
    "editor.defaultFormatter": "golang.go",
    "editor.codeActionsOnSave": {
      "source.organizeImports": "explicit"
    }
  },
  "files.eol": "\n"
}
```

これにより、保存時の自動 `gofmt` 適用、コードレンズからのテスト実行（`run test` / `debug test`）、改行コード LF の統一が有効になります。

---

## 5. Antigravity と pi（ローカル LLM）の併用

### `pi` のインストール

`pi`（`@earendil-works/pi-coding-agent`、Node.js 22.19 以上が必要）を WSL2 側へグローバルインストールします。

```bash
npm install -g --ignore-scripts @earendil-works/pi-coding-agent
pi --version
```

初回起動時は `pi` を実行し、プロバイダ認証（`/login`）または `~/.pi/agent/models.json`（ローカル LLM / OpenAI 互換エンドポイント設定）を行います。

### 併用時の運用ルール

Antigravity と `pi`（ローカル LLM）の両方で同じ WSL2 リポジトリを安全に扱うため、以下の運用を推奨します。

1. **同一の WSL2 パスを起点にする**
   - `pi` は WSL2 のシェル上で `/home/<user>/projects/anim-runner` に移動してから起動します。
   - Antigravity / VS Code も Remote - WSL で同じディレクトリを開きます（Windows 側 UNC パス `\\wsl$\...` から直接開かない）。
2. **`AGENTS.md` を共通ルールとして運用する**
   - リポジトリ直下の `AGENTS.md` は Antigravity と `pi` の両方で自動的に読み込まれます。新しいルールや合意事項が生まれたら `AGENTS.md` に反映してください。
3. **同時編集の競合を避ける**
   - Antigravity と `pi` で同時に同一ファイルを書き換えないようにし、変更の区切りごとに `git status` / `git diff` と `make check` で状態を確認します。
4. **タスク完了時の検証・コミット・Push は AI に委任する**
   - `AGENTS.md` に従い、AI ツールはタスク完了時に `make check` 等の検証を通過させたうえで、小さくレビュー可能な単位で `git commit` および `git push`（PR が必要な場合は PR 作成まで。ユーザーからの明示指示なしにセルフマージしない）を実行します。

---

## 6. Git の基本的な運用

### 初期設定・規約
- デフォルトブランチは `main` です。
- ブランチ運用は **軽量 GitHub Flow（GitHub Issue は PR 必須）** を採用しています：
  - **GitHub Issue に紐づく作業は、変更規模・内容（ドキュメント修正や軽微な修正を含む）に関わらず必ずトピックブランチを作成し、GitHub PR 上で CI とレビューを確認してから `main` へマージします**（`main` への直接コミットやレビュー前の手動クローズは行いません）。
  - Issue に紐づかないアドホックな小さな変更（typo・軽微なドキュメント修正等）は `main` へ直接コミット＆Push して構いません。
  - Issue 外であっても中〜大きな変更（機能追加・大きめの改修）は `feat/...` / `fix/...` ブランチを切って Push し、GitHub PR 上で CI とレビューを確認してから `main` へマージします。
- 改行コードは `.gitattributes`（`* text=auto eol=lf`）により LF に統一しています。
- 変更は小さくレビュー可能な単位に分け、コミット前に必ず `make check` を通してください。

### GitHub リモートリポジトリの接続
GitHub 上で空のリポジトリ `138nono/anim-runner` を作成したあと、以下で `origin` を設定します（SSH の例）：

```bash
git remote add origin git@github.com:138nono/anim-runner.git
# HTTPS を利用する場合:
# git remote add origin https://github.com/138nono/anim-runner.git
```

初回コミット・Push の例：

```bash
git status
git add .
git commit -m "chore: initialize development environment"
git push -u origin main
```

---

## 7. Makefile の利用方法

よく使う開発コマンドを `Makefile` に定義しています。

| コマンド | 内容 |
| :--- | :--- |
| `make build` | `./cmd/anim-runner` を `bin/anim-runner` にビルド |
| `make build-cross` | `linux` / `darwin` / `windows`（`amd64` / `arm64`）の 6 ターゲットクロスビルドを検証 |
| `make test` | `go test ./...` でユニットテストを実行 |
| `make test-race` | `go test -race ./...` でデータ競合検出付きテストを実行 |
| `make lint` | `golangci-lint run` で静的解析を実行 |
| `make fmt` | `gofmt -w .` で全 Go ファイルをフォーマット |
| `make check` | `gofmt` 差分チェック（差分があれば非ゼロ終了）→ `go vet ./...` → `make test` → `make lint` |
| `make clean` | `bin/` およびカバレッジ生成物を削除 |

---

## 8. GitHub Actions CI

`.github/workflows/ci.yml` により、`main` ブランチへの `push` およびすべての `pull_request` で自動検証が走ります。

- **実行環境**: `ubuntu-latest`
- **Go セットアップ**: `actions/setup-go@v5` にて `go-version-file: go.mod` を読み込み、依存キャッシュ（`cache: true`）を有効化
- **実行ステップ**:
  1. `gofmt -l .` によるフォーマット差分チェック（未フォーマットファイルがあれば非ゼロで失敗）
  2. `go vet ./...`
  3. `go test -race ./...`
  4. `golangci/golangci-lint-action@v7`（`version: v2.15`）による静的解析
  5. `go build ./...`（実行ホストの `linux/amd64` ビルド確認）
  6. 残り 5 ターゲット（`linux/arm64`・`darwin`/`windows` の `amd64`/`arm64`）向けクロスコンパイル検証（計 6 ターゲット網羅）

PR 作成前・Push 前にローカルで `make check`、`make test-race`、`make build-cross` を実行することで、CI と同等の確認ができます。

---

## 9. リリース手順（GoReleaser）

`.goreleaser.yaml` と `.github/workflows/release.yml` により、`v*` タグの Push をトリガーに GitHub Releases が自動作成されます。

1. `main` ブランチで `make check`・`make test-race`・`make build-cross` が通ることを確認する。
2. タグ作成前に `cmd/anim-runner/main.go` のデフォルト `version` 変数（`-ldflags -X` 注入対象のため `var`）をリリースバージョンへ更新してコミットする。依存ライブラリを更新した場合は `THIRD_PARTY_NOTICES` も最新化する。
3. セマンティックバージョンの注釈付きタグを作成して Push する（例：`vX.Y.Z` を対象バージョンに置換）：
   ```bash
   git tag -a vX.Y.Z -m "Release vX.Y.Z"
   git push origin vX.Y.Z
   ```
4. GitHub Actions の `Release` ワークフローが `go test -race ./...` を通過したあと、6 ターゲットのアーカイブ（`LICENSE` / `README.md` / `THIRD_PARTY_NOTICES` / `docs/config.example.toml` 同梱）と `checksums.txt` を公開します。
