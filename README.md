# anim-runner

日本語 | [English](README.en.md)

`anim-runner` は、開発コマンドの実行中・完了時にターミナル下部へ GIF アニメーションとステータスを描画する Go 製 CLI ツールです。  
子プロセスの標準出力・標準エラー出力および終了コードの透過性を維持しながら、日常のコマンド実行を楽しく可視化します。

![anim-runner demo in Windows Terminal (Sixel)](docs/assets/demo.gif)

## 主な特徴

- **透過的な実行**: PTY（Unix）/ ConPTY（Windows）経由で出力と終了コードをそのまま維持。非 TTY・パイプ・リダイレクト・CI 環境や代表的な対話型コマンド（`vim` / `ssh` / `less` 等）では自動的に素通し（Passthrough Mode）へフォールバックします。
- **同梱 GIF & カスタム GIF 対応**: デフォルトのオリジナル GIF（`running` / `long_running` / `success` / `failure` の 4 ステート）をバイナリに同梱。設定ファイルやフラグで手元の GIF へ差し替え可能です。
- **マルチレンダラー**: TrueColor ハーフブロック（`halfblock`）、Sixel（`sixel`）、Kitty グラフィックスプロトコル（`kitty`）に対応し、デフォルトの `auto` で環境変数と DA1 端末問い合わせにより自動判定します（画像表示有効な IDE 統合端末や WSL2/SSH 経由の Windows Terminal でも Sixel を自動検出。高レイテンシな SSH 環境やシェルフック経由で起動時の問い合わせ往復を完全に省きたい場合は `config.toml` で `renderer` を明示指定できます）。
- **透過シェルフック**: `bash` / `zsh` / `PowerShell` 向けのフックを生成し、普段どおり `go test` や `docker build` を叩くだけで自動適用できます。
- **ログキーワード検知**: 実行中のログ出力（ANSI カラー除去後）から文字列・正規表現をリアルタイム検知し、アニメーションやラベルを動的に切り替えられます。
- **オプトイン端末通知**: コマンド完了時・長時間実行到達時・ログ検知時に、端末ベル / OSC 9 / OSC 99 で通知できます（デフォルト OFF）。

## 対応環境

| 環境 | 動作モード | 備考 |
| :--- | :--- | :--- |
| Linux / WSL2 (Ubuntu 等) | Managed Mode（フル機能） | TrueColor 対応ターミナル推奨（Sixel は Windows Terminal v1.22+ 等で動作） |
| macOS | Managed Mode（フル機能） | Kitty / WezTerm / iTerm2 / Ghostty 等 |
| Windows（ネイティブ） | Managed Mode（ConPTY） | Windows 10 1809+ / Windows Terminal 推奨（ConPTY・VT 非対応環境では安全に Passthrough へフォールバック） |

### IDE 統合端末で高精細表示（Sixel）を使う

VS Code・Cursor・Antigravity・Windsurf などの統合端末（xterm.js ベース）は、デフォルトでは画像表示が無効のため TrueColor ハーフブロック（`halfblock`）へフォールバックします。高精細な Sixel 表示を有効にするには、IDE の `settings.json` に以下を追加してください。

```json
{
  "terminal.integrated.enableImages": true
}
```

設定を有効化して統合端末を再起動すると、`anim-runner` のデフォルト設定（`renderer = "auto"`）は DA1 端末問い合わせにより Sixel 対応を自動検出し、`sixel` 描画へ切り替わります。

高レイテンシな Remote SSH 環境やシェルフック経由で起動時の DA1 問い合わせ往復を省きたい場合は、`~/.config/anim-runner/config.toml` で明示指定できます（実行時フラグ `--renderer sixel` でも上書き可能です）。

```toml
[default]
renderer = "sixel"
```

※ `"terminal.integrated.enableImages": true` が無効なまま `renderer = "sixel"` を強制指定すると正しく描画されないため、必ず IDE 側の設定を有効にしたうえで利用してください（`[default]` で `sixel` を固定した場合は非対応端末や `tmux` 等でも自動フォールバックしません）。なお、`renderer = "auto"` のまま利用すれば、`tmux` / `screen` / `zellij` 配下や非対応端末等では端末の崩れを防ぐため安全に `halfblock` へフォールバックします。

## インストール

### Homebrew（macOS / Linux）

```bash
brew install --cask 138nono/tap/anim-runner
```

※ Homebrew Tap リポジトリ（`138nono/homebrew-tap`）公開後に利用できます。macOS で未署名バイナリに対する Gatekeeper 警告が表示される場合は、システム設定（プライバシーとセキュリティ）から許可するか、`xattr -dr com.apple.quarantine "$(brew --prefix)/Caskroom/anim-runner"` を実行してください。

### Scoop（Windows）

```powershell
scoop bucket add 138nono https://github.com/138nono/scoop-bucket
scoop install 138nono/anim-runner
```

※ Scoop Bucket リポジトリ（`138nono/scoop-bucket`）公開後に利用できます。

### `go install`

```bash
go install github.com/138nono/anim-runner/cmd/anim-runner@latest
```

※ Go `1.27.5` 以降が必要です。また、`$(go env GOPATH)/bin`（`GOBIN` 設定時は `$(go env GOBIN)`）に `PATH` が通っていることを確認してください。

### GitHub Releases からバイナリを取得

[Releases ページ](https://github.com/138nono/anim-runner/releases) からお使いの OS / アーキテクチャ（Linux / macOS / Windows の `amd64` / `arm64`）向けアーカイブをダウンロードし、`anim-runner` を `PATH` 配下へ配置します。

## 使い方

### 1. 単発実行

```bash
# 任意のコマンドをラップして実行
anim-runner -- go test -v ./...

# カスタム GIF・表示高さ・長時間実行への切り替え時間を指定
anim-runner --height 8 --long-running-after 3s --running-gif ./my.gif -- make test

# Sixel や Kitty プロトコルでの高精細描画を指定
anim-runner --renderer sixel -- go test -v ./...

# 完了時・長時間実行時のオプトイン端末通知を有効化
# （通知プロトコル指定フラグ: --notify-protocol auto|bell|osc9|osc99|off）
anim-runner --notify --notify-min-duration 10s --notify-on-long-running -- go test ./...

# 設定ファイルを明示指定して実行
# （ステート別 GIF フラグ: --running-gif / --long-running-gif / --success-gif / --failure-gif）
anim-runner --config ~/.config/anim-runner/config.toml -- go test ./...

# アニメーションを無効化して素通し実行 / バージョン確認
anim-runner --no-anim -- ls -la
anim-runner --version
```

### 2. アニメーションのプレビュー（`preview`）

同梱 GIF や手元のカスタム GIF の見え方をターミナル上で即座に確認できます。

```bash
# 全 4 ステート（running / long_running / success / failure）を順にプレビュー
anim-runner preview

# 特定ステート・レンダラー・カスタム GIF・config.toml 設定をプレビュー
anim-runner preview --renderer sixel
anim-runner preview --state long_running --duration 3s
anim-runner preview --gif ./my.gif --height 8
anim-runner preview --config ~/.config/anim-runner/config.toml
```

※ `--config` を省略した場合は、`config.toml` を自動読込せずバイナリ同梱のデフォルト GIF をプレビューします。

### 3. 透過ラッパー（日常利用）

`anim-runner` を `PATH` に配置したうえで、シェル設定に 1 行追加します。

```bash
# ~/.bashrc の場合
eval "$(anim-runner init bash)"

# ~/.zshrc の場合
eval "$(anim-runner init zsh)"
```

```powershell
# PowerShell ($PROFILE) の場合（`pwsh` / Windows PowerShell 5.1 両対応）
# ※ Windows PowerShell 5.1 で日本語等の非 ASCII パスを含む場合は、事前に
#    `[Console]::OutputEncoding = [Text.Encoding]::UTF8` を設定してください
anim-runner init powershell | Out-String | Invoke-Expression
```

ローカルビルドしたバイナリで試す場合は `--bin` で絶対パスを指定できます（`--config` で設定ファイルパスも固定可能です）。

```bash
eval "$(./bin/anim-runner init bash --bin "$PWD/bin/anim-runner")"
```

※ デフォルトのフック対象は `go`（`build` / `test` / `vet`）と `docker`（`build`）です。`config.toml` の `[[commands]]` に新しいコマンド名を追加した場合は、シェルを再読み込み（`eval "$(anim-runner init ...)"` を再実行）してください。  
※ Managed Mode では `y/N` 確認やパスワード入力などの対話プロンプトを安全に PTY へ転送します。全画面 TUI や対話シェル（`vim` / `less` / `docker exec -it` 等）は `passthrough_commands` / `passthrough = true` に登録するか、`ANIM_RUNNER_DISABLE=1 <command>`（または単発実行の `--no-anim`）で素通し実行してください。

### 4. 設定ファイル（`config.toml`）・ログ検知・オプトイン通知

XDG Base Directory 準拠で `~/.config/anim-runner/config.toml`（`$XDG_CONFIG_HOME` があれば優先）を読み込みます。設定ファイルがなくてもデフォルト設定と同梱 GIF でそのまま動作します。

- **コマンド別設定（`[[commands]]`）**: コマンド・サブコマンドごとにレンダラー、GIF、高さ、長時間閾値、通知設定、パススルー設定を上書きできます。`git -C /path status` や `docker --context prod build` のように値を取るグローバルフラグが前にある場合も主要 CLI は自動判定し、独自 CLI 向けには `[global_value_flags]` / `global_value_flags` で追加定義できます。
- **ログキーワード検知（`[[log_rules]]` / `[[commands.log_rules]]`）**: ログ出力（ANSI カラー除去後）に部分文字列や正規表現が一致した瞬間に、アニメーション・ラベルを動的に切り替えられます。
- **オプトイン端末通知**: `notify = true`、`notify_protocol = "auto"|"bell"|"osc9"|"osc99"|"off"`、`notify_min_duration_ms`、`notify_on_long_running = true` およびルール単位の `notify = true` で通知を設定できます（デフォルト OFF。Windows Terminal や tmux / VS Code 統合端末などの不明・非対応環境では `auto` が安全な `bell` へフォールバックし、Passthrough Mode では一切通知しません）。

設定の雛形は [`docs/config.example.toml`](docs/config.example.toml) を参照してください。

### 5. 環境・設定の診断（`doctor`）

現在の端末環境（TTY 判定・端末サイズ・セルピクセル寸法・主要環境変数）、自動判定されるレンダラー（`sixel` / `kitty` / `halfblock`）と通知プロトコル、読み込まれる `config.toml` パスと設定の妥当性を一覧表示します。`halfblock` へフォールバックした場合には、その理由と高精細表示（Sixel / Kitty）を有効化するヒントもあわせて案内します。

```bash
# 現在の環境とデフォルト config.toml を診断
anim-runner doctor

# 特定の設定ファイルを検証 / DA1 端末問い合わせをスキップして診断
anim-runner doctor --config ~/.config/anim-runner/config.toml
anim-runner doctor --no-probe
```

※ バグ報告の Issue を作成する際は、`anim-runner doctor` の出力を添えていただけると調査がスムーズになります。

## 開発・コントリビュート

ソースからのビルドやテストの基本コマンドは以下のとおりです。

```bash
make build      # bin/anim-runner をビルド
make test       # ユニットテスト
make test-race  # Race Detector 付きテスト
make check      # gofmt / go vet / test / golangci-lint を一括実行
```

コントリビューション手順・必要なツール・ディレクトリ構成・CI・リリース手順などの詳細は以下を参照してください。

- [コントリビューションガイド (`CONTRIBUTING.md`)](CONTRIBUTING.md)
- [セキュリティポリシー (`SECURITY.md`)](SECURITY.md)
- [開発ガイド (`docs/development.md`)](docs/development.md)
- [要件定義・設計仕様書 (`docs/architecture/specification.md`)](docs/architecture/specification.md)

## ライセンス

本リポジトリは、ソースコードとバイナリ同梱のデフォルト GIF アセットでライセンスを分離して管理しています。

- **ソースコード**: [MIT License](LICENSE)
- **同梱 GIF アセットおよびデモ GIF（`assets/*.gif`, `docs/assets/demo.gif`）**: [CC BY-NC-ND 4.0](assets/LICENSE)（非営利・改変禁止）
  - デフォルト GIF（およびそれを収録した `docs/assets/demo.gif`）は作者のペットをモチーフに AI 生成ツールを用いて作成したオリジナルアセットであり、ルートの MIT License は適用されません。
  - `anim-runner` のビルド・実行での表示や、CC BY-NC-ND 4.0 に従った非営利・無改変・クレジット表記ありの共有は許可されていますが、**商用利用（NC）・改変物の配布（ND）・クレジットなし再配布（BY）は禁止**です（なお作者のペットをモチーフにしているため、GIF 単体での抜き出し・再配布は任意のお願いとしてお控えください）。
  - 純粋な MIT License としてフォークや商用再配布を行いたい場合は、ビルド前に `assets/` 配下の 4 つの GIF ファイルを同名のご自身の GIF ファイルへ差し替える（または削除のうえ `assets/embed.go` を修正する）とともに、`docs/assets/demo.gif` と `assets/LICENSE` を削除してビルドしてください。

依存するサードパーティライブラリのライセンス一覧は [`THIRD_PARTY_NOTICES`](THIRD_PARTY_NOTICES) に記載しています。
