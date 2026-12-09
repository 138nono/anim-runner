# anim-runner

`anim-runner` は、開発コマンドの実行中・完了時にターミナル下部へ GIF アニメーションとステータスを描画する Go 製 CLI アプリケーションです。  
子プロセスの標準出力・標準エラー出力および終了コードの透過性を維持しながら、日常のコマンド実行を楽しく可視化することを目指します。

> **現在のステータス**: `v0.3.1` リリース済み（Phase 6 完了：単発実行・透過シェルフック `init bash/zsh`・`config.toml`・`long_running`・ログキーワード検知 `log_rules`・`preview`・マルチレンダラー `halfblock`/`sixel`/`kitty`・GoReleaser リリース基盤）

## インストール

### `go install` でインストール（推奨）
```bash
go install github.com/138nono/anim-runner/cmd/anim-runner@latest
```
※ `$(go env GOPATH)/bin` に `PATH` が通っていることを確認してください。

### GitHub Releases からバイナリを取得
[Releases ページ](https://github.com/138nono/anim-runner/releases) からお使いの OS / アーキテクチャ（Linux / macOS / Windows の `amd64` / `arm64`）向けアーカイブをダウンロードし、`anim-runner` を `PATH` 配下へ配置します。
※ PTY を用いた Managed Mode は Linux（WSL2 Ubuntu）/ macOS 等の Unix 系環境を対象としており、Windows ネイティブバイナリは安全に Passthrough Mode へフォールバックします。

## 開発環境

- **ホスト OS**: Windows 11
- **開発・実行環境**: WSL2 (Ubuntu 22.04 LTS)
- **ターミナル**: Windows Terminal
- **エディタ**: VS Code + Remote - WSL
- **AI 開発ツール**: Antigravity + pi（ローカル LLM）

## 必要なツール

| ツール | 確認済みバージョン / 要件 | 用途 |
| :--- | :--- | :--- |
| Go | `1.27.4`（`go.mod` に準拠） | ビルド・テスト |
| GNU Make | `4.3`（`build-essential` に同梱） | 開発タスク実行 |
| gcc | `11.4.0`（`build-essential` に同梱） | `go test -race`（Race Detector） |
| golangci-lint | `v2.15.0`（v2 系） | 静的解析 |
| Git | `2.34.1` 以上 | ソース管理 |

環境構築の詳細は [`docs/development.md`](docs/development.md) を参照してください。

## 使い方

### 1. 単発実行モード
```bash
# バイナリをビルド
make build

# 任意のコマンドをラップして実行
./bin/anim-runner -- go test -v ./...

# カスタム GIF や高さ・長時間実行切り替え時間を指定
./bin/anim-runner --height 8 --long-running-after 3s --running-gif ./my.gif -- make test

# Sixel（Windows Terminal v1.22+ 等）や Kitty プロトコルでの高精細描画を指定
./bin/anim-runner --renderer sixel -- go test -v ./...

# 完了時・長時間実行時のオプトイン端末通知（ベル / OSC 9 / OSC 99）を有効化
./bin/anim-runner --notify --notify-min-duration 10s --notify-on-long-running -- go test ./...

# 設定ファイルを明示指定して実行（各ステート GIF 個別指定: --running-gif / --long-running-gif / --success-gif / --failure-gif）
./bin/anim-runner --config ~/.config/anim-runner/config.toml -- go test ./...

# アニメーションを無効化して素通し実行 / バージョン確認
./bin/anim-runner --no-anim -- ls -la
./bin/anim-runner --version
```

### 2. アニメーションのプレビュー（`preview`）
同梱 GIF や手元のカスタム GIF の見え方をターミナル上で即座に確認できます：

```bash
# 全 4 ステート（running / long_running / success / failure）を順にプレビュー
./bin/anim-runner preview

# 特定ステート・レンダラー・カスタム GIF・config.toml 設定をプレビュー
./bin/anim-runner preview --renderer sixel
./bin/anim-runner preview --state long_running --duration 3s
./bin/anim-runner preview --gif ./my.gif --height 8
./bin/anim-runner preview --config ~/.config/anim-runner/config.toml
```
※ `--config` を省略した場合は、`config.toml` を自動読込せずバイナリ同梱のデフォルト GIF をプレビューします。

### 3. 透過ラッパーモード（日常利用）
`anim-runner` を `PATH` に配置（または `--bin` で絶対パス指定）したうえで、シェル設定に 1 行追加します：

```bash
# ~/.bashrc の場合
eval "$(anim-runner init bash)"

# ~/.zshrc の場合
eval "$(anim-runner init zsh)"
```

開発中のバイナリで試す場合：
```bash
eval "$(./bin/anim-runner init bash --bin "$PWD/bin/anim-runner")"
go test -v ./...
```

### 4. 設定ファイル（`config.toml`）・ログキーワード検知・オプトイン通知
XDG Base Directory 準拠で `~/.config/anim-runner/config.toml`（`$XDG_CONFIG_HOME` があれば優先）を読み込みます。未配置でもデフォルト設定とバイナリ同梱 GIF でそのまま動作します。  
`[[log_rules]]`（またはコマンド別の `[[commands.log_rules]]`）を定義すると、実行中のログ出力（ANSI カラー除去後）から部分文字列や正規表現に一致した瞬間にアニメーション・ラベルを動的に切り替えられます。  
また、`notify = true`・`notify_protocol = "auto"|"bell"|"osc9"|"osc99"|"off"`・`notify_min_duration_ms`・`notify_on_long_running = true` およびルール単位の `notify = true` により、完了時・長時間実行到達時・ログ検知時のオプトイン端末通知も設定できます（デフォルト OFF。Windows Terminal や tmux / VS Code 統合端末などの不明・非対応環境では `auto` が安全な `bell` へフォールバックし、Passthrough Mode では一切通知しません）。設定の雛形は [`docs/config.example.toml`](docs/config.example.toml) を参照してください。

## ビルド方法

```bash
# バイナリを bin/anim-runner にビルド
make build

# 6 ターゲット（linux/darwin/windows × amd64/arm64）のクロスビルド検証
make build-cross

# または Go コマンドで全パッケージのビルド確認
go build ./...
```

## テスト・検証方法

```bash
# ユニットテスト
make test

# Race Detector 付きテスト
make test-race

# コードフォーマット（自動整形）
make fmt

# 静的解析（golangci-lint）
make lint

# フォーマット差分チェック + go vet + test + lint を一括実行
make check

# ビルド・カバレッジ生成物の削除
make clean
```

## ディレクトリ構成

```text
anim-runner/
├── .github/
│   └── workflows/
│       ├── ci.yml                  # GitHub Actions CI 設定（fmt / vet / test -race / lint / build / cross-build）
│       └── release.yml             # タグ Push 時の GoReleaser 自動リリース設定
├── assets/
│   ├── embed.go                    # //go:embed によるデフォルト GIF 同梱
│   ├── default_running.gif         # オリジナルドット絵 GIF（実行中）
│   ├── default_long_running.gif    # オリジナルドット絵 GIF（長時間実行中）
│   ├── default_success.gif         # オリジナルドット絵 GIF（成功時）
│   └── default_failure.gif         # オリジナルドット絵 GIF（失敗時）
├── cmd/
│   └── anim-runner/
│       ├── main.go                 # CLI エントリポイント（単発実行 / init bash|zsh / --hook / --version）
│       ├── preview.go              # `anim-runner preview` サブコマンド
│       ├── signal_unix.go          # Unix 向けシグナル再送出・プレビュー端末監視
│       └── signal_other.go         # 非 Unix 向けスタブ実装
├── internal/
│   ├── animation/                  # GIF デコード・Disposal 合成・リサイズ
│   ├── config/                     # XDG 準拠 config.toml ロード・コマンド/サブコマンドマッチング
│   ├── renderer/                   # マルチレンダラー（halfblock / sixel / kitty）プリベイク・レイアウト
│   ├── runner/                     # Managed Mode（PTY）と Passthrough Mode の実行・シグナル制御
│   ├── shell/                      # bash / zsh 透過シェルフック生成
│   ├── state/                      # 実行ステート・表示時間管理・ログキーワード検知（LogMatcher）
│   └── terminal/                   # TTY 判定・下部固定描画領域（FooterRegion）・オプトイン通知・端末復旧ガード
├── docs/
│   ├── architecture/
│   │   └── specification.md        # 要件定義・設計仕様書（v2.2）
│   ├── config.example.toml         # config.toml の設定テンプレート
│   └── development.md              # 開発環境構築・運用ガイド
├── .gitattributes                  # 改行コード（LF）統一設定
├── .gitignore                      # Git 除外設定
├── .golangci.yml                   # golangci-lint (v2) 設定
├── .goreleaser.yaml                # クロスコンパイル・リリースアーカイブ設定（GoReleaser v2）
├── AGENTS.md                       # 開発・設計・Git 運用ルール
├── LICENSE                         # MIT License（ソースコードおよび同梱 GIF アセット）
├── Makefile                        # 開発用タスク定義
├── README.md
├── THIRD_PARTY_NOTICES             # 依存ライブラリのライセンス一覧
├── go.mod
└── go.sum
```

## ライセンス

本プロジェクトのソースコードおよびバイナリ同梱のオリジナルドット絵 GIF アセット（`assets/default_*.gif`）は、いずれも [MIT License](LICENSE) のもとで提供されます。  
依存するサードパーティライブラリのライセンス一覧は [`THIRD_PARTY_NOTICES`](THIRD_PARTY_NOTICES) に記載しています。

## ドキュメント

- [要件定義・設計仕様書 (`docs/architecture/specification.md`)](docs/architecture/specification.md)
- [開発ガイド (`docs/development.md`)](docs/development.md)
- [エージェント・開発運用ルール (`AGENTS.md`)](AGENTS.md)
