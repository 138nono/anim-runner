---
title: anim-runner 要件定義・基本仕様書 (v2.2)
date: 2026-12-02
tags:
  - project/anim-runner
  - golang
  - cli
  - spec
status: 全バックログ実装済み（Phase 6 / v0.4.1 反映済み）
---

# anim-runner 要件定義・基本仕様書 (v2.2)

## 1. プロジェクト概要・コンセプト
コマンド実行中にターミナル上でGIFアニメーションを描画するGo製CLIラッパーツール。
単なる待ち時間のインジケーターにとどまらず、**「日常のコマンド実行そのものを楽しくする（ビルド成功で喜ぶ、失敗でダメージを受ける等）」** 体験を提供する。

* **ターゲット環境**: WSL2 (Ubuntu) + Windows Terminal、macOS、および Windows ネイティブ（ConPTY / Windows Terminal）

---

## 2. 起動方式とコマンド管理要件

### 2.1 起動スタイル（ハイブリッド対応）
1. **透過ラッパーモード（日常利用）**
   * シェル関数フック（`eval "$(anim-runner init zsh/bash)"`、`anim-runner init powershell | Out-String | Invoke-Expression` 等）により、普段通り `go build` 等の標準コマンドを打つだけで透過的に発火する。
2. **単発実行モード（明示的利用）**
   * `anim-runner [flags] -- <command> [args...]` の形式で任意のコマンドをラップして実行できる。
3. **補助サブコマンド（確認・診断）**
   * `anim-runner preview [flags]`: コマンド実行を伴わずに、同梱デフォルト GIF・指定 GIF（`--gif`）・設定ファイル（`--config`）の各ステートおよびレンダラーでの描画をプレビューする。
   * `anim-runner doctor [--config <path>] [--no-probe]`: 現在の端末環境（TTY 判定・端末サイズ・セルピクセル寸法・主要環境変数）、自動判定されるレンダラー（DA1 問い合わせ結果およびフォールバック理由・高精細化のヒント）と通知プロトコル、`config.toml` の解決パスおよび妥当性を診断表示する。公開 Issue への貼り付け時に機密情報や OS ユーザー名が露出しないよう、接続情報等を含む環境変数のマスク（`(set; redacted)`）および設定パス・警告メッセージ内のホームディレクトリ短縮（`~`）を行う。

### 2.2 対象コマンドとGIFの割り当て管理
* 設定ファイル（例: `~/.config/anim-runner/config.toml`）にて、対象コマンドおよびサブコマンド（例: `go build`, `go test`, `docker build`）を定義する。
* **コマンド（＋サブコマンド）ごと**、かつ **ステートごと** に異なるGIFファイルを割り当て可能にする。
* 設定ファイルやGIFが未指定の環境でも単体動作するよう、バイナリ内にデフォルトGIFを同梱（`//go:embed`）する。

---

## 3. ステート（状態）と画面演出要件

### 3.1 ステートの種類
基本の 4 ステートに加え、`config.toml` の `log_rules` によるログ検知での動的切り替えに対応する。

| ステート | 発火条件・タイミング | 表示内容イメージ |
| :--- | :--- | :--- |
| **`running`** | コマンド実行開始時 | 実行中 GIF ＋ コマンド名・経過時間（例: `Running: go build (1.2s)`） |
| **`long_running`** | 実行時間が閾値（デフォルト 5 秒、`long_running_after_ms` で設定可）を超過時 | 長時間実行 GIF ＋ 継続メッセージ・経過時間（例: `Still running: docker build . (6.5s)`） |
| **ログ検知ルール（`log_rules`）** | 実行中ログ（ANSI 除去後）が `config.toml` の部分文字列／RE2 正規表現に一致時（優先度制御あり） | ルール指定 GIF（省略時は `long_running` 用 GIF／未設定時は同梱デフォルト）＋ カスタムラベル・経過時間（例: `Test Failed: go test ./... (1.8s)`） |
| **`success`** | Exit Code `0` で正常終了時 | 成功 GIF（エフェクト） ＋ 成功メッセージ・所要時間 |
| **`failure`** | Exit Code `0以外` で異常終了時 | 失敗 GIF（エフェクト） ＋ 失敗メッセージ・Exit Code |

### 3.2 描画方式とフォーマット
* **入力フォーマット**: GIFアニメーション（透過GIFの背景抜け処理に対応）
* **レンダリング方式（マルチプロトコル対応：`auto` / `halfblock` / `sixel` / `kitty`）**:
  * **`halfblock`（標準フォールバック）**: ハーフブロック文字（`▀` / `▄`）＋ ANSI 24bit フルカラー（TrueColor）
  * **`sixel`**: DEC Sixel グラフィックスプロトコル（`P2=1` 透過背景・パレット量子化・RLE 圧縮・`DECSC`/`DECRC` カーソル制御）。Windows Terminal（v1.22+）・IDE 統合端末（xterm.js の画像表示有効時）・foot・mlterm 等に対応
  * **`kitty`**: Kitty グラフィックスプロトコル（32bit RGBA・4096B チャンク分割・実行中プレースメント置換＆完了時履歴固定）。Kitty・WezTerm・Ghostty 等に対応
  * **`auto`（デフォルト）**: 明示指定（`--renderer` / `config.toml`）を最優先としつつ、まず環境変数（`KITTY_WINDOW_ID` / `TERM_PROGRAM` / `WT_SESSION` / `TERM` 等）から高速に判定する。マルチプレクサ（`tmux` / `screen` / `zellij`）や非対応端末（`TERM=dumb`・Apple Terminal・JetBrains JediTerm）では問い合わせを行わず安全に `halfblock` を選択する。VS Code / Antigravity / Cursor / Windsurf 等の IDE 統合端末（親環境の `WT_SESSION` / `KITTY_WINDOW_ID` を継承していても環境変数ショートカットは信用しない）や `WT_SESSION` 未伝播の WSL2 / SSH 等の不明端末では、同一のフォアグラウンド TTY に接続されている場合のみ一時的に非カノニカル・エコー無効モードへ切り替えて DA1（`\x1b[c`）を短タイムアウト（ローカル 50ms / SSH 環境変数検知時 200ms）で問い合わせ、応答パラメータに Sixel 対応を示す `4` が含まれる場合に `sixel`、それ以外・タイムアウト時は `halfblock` を選択する。問い合わせ送信前の既存タイプアヘッド入力検知による入力保護と、シグナル中断時を含む確実な端末設定復旧を行う（なお DA1 送信後〜応答到着の短い窓内に打鍵された入力は DA1 応答の読み取りに伴って消費・破棄され得る。高レイテンシな SSH 経路での遅延応答リスクや毎起動時の DA1 往復を完全に避けたい場合は、`config.toml` の `renderer` または `--renderer` の明示指定を推奨）
* **事前コンパイル**: 子プロセスのCPU負荷を奪わないよう、起動時に全フレームを対象プロトコルのエスケープ文字列へ変換（プリベイク）してメモリに保持する。
* **付帯情報**: アニメーションの横（または下）に現在のステートに応じたステータステキストを表示する。

### 3.3 発火タイミングと完了時の画面処理・オプトイン通知
* **即時発火＋最低表示時間の保証**:
  * 起動ディレイ閾値は設けず、実行と同時に描画を開始する。
  * 一瞬（数十ms）で終わる処理でも画面のチラつきを防ぎアニメーションを認識できるよう、`running` ステートの最低表示時間（例: 200ms〜300ms程度）および完了エフェクトの表示時間（例: 400ms〜500ms程度）を確保する。
* **完了後の画面維持（履歴残し）**:
  * プロセス完了時、アニメーション領域を消去せず **`success` / `failure` の最終フレーム（静止画）とステータステキストを綺麗にターミナル上に残したまま** プロンプトへ復帰する。
* **オプトイン通知（デフォルト OFF）**:
  * `config.toml`（`notify` / `notify_protocol` / `notify_on_complete` / `notify_on_long_running` / `notify_min_duration_ms` / `log_rules[].notify`）または CLI フラグ（`--notify` / `--notify-protocol` / `--notify-min-duration` / `--notify-on-long-running`）により、`long_running` 到達時（`log_rules` ヒット中も独立発火）・特定 `log_rules` ヒット時・コマンド完了時に端末通知を送出できる（明示的な `--notify=false` またはコマンド別 `notify = false` は `log_rules` 通知も含めて抑止する）。
  * プロトコルは `auto` / `bell`（`\a`） / `osc9`（iTerm2・WezTerm・Mintty・ConEmu 等） / `osc99`（Kitty・Ghostty・foot 等） / `off` に対応し、`auto` は環境変数から非ブロッキングに自動判定して Windows Terminal・マルチプレクサ（tmux/screen/zellij）・IDE 統合端末・不明端末では安全な `bell`（`TERM=dumb` では `off`）へフォールバックする（`osc9` / `osc99` は明示指定可能）。
  * 非 TTY・Passthrough Mode および中断（`SIGINT`/`SIGTERM`）時は通知を一切送出せず、通知本文にはコマンド名（および安全な先頭サブコマンドのみ）を使用して引数全文の秘匿情報露出を防ぎつつ、OSC ペイロード内の制御文字をサニタイズして出力・ログ透過性を維持する。

---

## 4. 入出力（I/O）制御要件

### 4.1 リアルタイムログとアニメーションのレイアウト
子プロセスの標準出力・標準エラー出力は、アニメーションの上部にリアルタイムで流す。

```text
$ go test -v ./...
=== RUN   TestCompositor
--- PASS: TestCompositor (0.02s)      <-- ① ログは上部へリアルタイムに流れ、スクロール履歴に残る
=== RUN   TestRenderer
                                      <-- ② 最下部に常にGIFアニメーションとステータスが追従する
  ██████████
  ██  ▀▀  ██   🔨 Running: go test -v ./... (0.8s)
  ██████████
```

### 4.2 実行モードの分離（Managed Mode / Passthrough Mode）
実行環境の TTY 状態およびコマンド種別に応じて、以下の 2 モードを明確に分離する。

1. **Managed Mode（制御実行）**
   * 端末（TTY）接続時かつ非対話・アニメーション対象コマンド実行時に選択する。
   * 子プロセスを **PTY（疑似端末）** 上で起動し、子プロセス側のカラー出力や進捗表示を維持しながら出力をリアルタイムに上部へ流し、最下部へ GIF アニメーションとステータスを描画する。
   * フォアグラウンド TTY 接続時は、親の `os.Stdin` を非カノニカル・エコー無効モード（`ISIG` / `OPOST` は維持）へ切り替えたうえでキャンセル可能な `poll` ループ経由で PTY へ安全に転送し、実行途中の `y/N` プロンプトやパスワード入力（エコー制御は子側 PTY に委譲）に対応する。子プロセス終了・`SIGINT`/`SIGTERM` 中断・`SIGTSTP` 停止時は必ず元の端末設定（termios）とカーソル状態を復旧し、`SIGCONT`（`fg`）で再適用する。
   * `SIGWINCH` によるウィンドウリサイズを PTY と描画領域の双方へ同期し、`SIGINT` / `SIGTERM` / `SIGQUIT` / `SIGHUP` を子プロセスグループへ転送する。`SIGTSTP` 受信時は子を `SIGSTOP` で一時停止しつつ自身も停止し、`SIGCONT` で子プロセスグループを再開する。
   * Windows ネイティブビルドでは、Windows ConPTY API（`CreatePseudoConsole` / `ResizePseudoConsole` / `ClosePseudoConsole`）とコンソール VT/入力モードガード（`ENABLE_VIRTUAL_TERMINAL_PROCESSING` / `ENABLE_PROCESSED_INPUT` 維持）、ConPTY 出力正規化フィルター（初期画面消去・タイトル変更・カーソル表示切替を除去しつつ SGR カラーや進捗上書きを維持）、ウィンドウサイズ監視、`Ctrl+C`（`0x03` 転送および 2 回目・キャンセル時の Job Object 終了）により Managed Mode を実現する。ConPTY または VT 出力が利用できない環境では安全に Passthrough Mode へフォールバックする。
   * Renderer 側の初期化・描画でエラーが発生した場合は子プロセスの実行を妨げず、Passthrough Mode へフォールバックまたは描画のみ停止して実行を継続する。
2. **Passthrough Mode（素通し実行）**
   * 非 TTY 環境（標準入力・標準出力・標準エラーのいずれかがパイプ・リダイレクトされている場合、CI 環境、エディタ裏実行等）、`TERM=dumb`、対話型コマンド・標準入力待ち受けコマンド、または明示的な無効化指定（`--no-anim` フラグ、`ANIM_RUNNER_DISABLE=1` 環境変数、設定の `passthrough = true` 等）時に選択する。
   * アニメーション描画・PTY 制御を一切行わず、`os/exec` で標準入出力（`Stdin` / `Stdout` / `Stderr`）をそのまま接続して実行する。

> **運用上の補足（Managed Mode / サブコマンド判定）**:
> * Managed Mode でも `y/N` 確認やパスワード入力等の簡易な対話プロンプトは PTY へ転送されるが、`vim` / `less` / `htop` / `docker exec -it` のような全画面 TUI や長時間対話シェルは引き続き `passthrough_commands`・`passthrough = true`・`--no-anim` で Passthrough Mode とすること。
> * `config.toml` のサブコマンド判定は、主要 CLI（`git` / `docker` / `kubectl` / `helm` / `make` / `npm` / `pnpm` / `yarn` / `cargo` / `terraform` 等）の値を取るグローバルフラグ（例: `git -C /path status`、`docker --context prod build`）を自動認識してスキップする。独自 CLI や追加フラグはトップレベルの `[global_value_flags]` または `[[commands]]` の `global_value_flags` で定義できる。

---

## 5. 非機能要件・フェイルセーフ

1. **終了コード（Exit Code）の完全透過**
   * 子プロセスが返した Exit Code を `anim-runner` 自身の Exit Code としてそのまま返し、`&&` や `||` で繋いだ後続コマンドの制御を絶対に壊さない。
2. **非TTY環境での自動バイパス**
   * パイプ処理（`| grep` 等）、リダイレクト（`>`）、CI環境、エディタ拡張機能（VS Codeの `gopls` 等）によるバックグラウンド実行時は、TTY判定によりアニメーション処理を一切スキップし、即座に本物のコマンドを実行する。
3. **ターミナル状態の絶対復旧**
   * `SIGINT` (Ctrl+C) や `SIGTERM` による強制中断時を含め、非表示にしたカーソル（`\x1b[?25h`）や変更したANSIカラー属性（`\x1b[0m`）を確実にリセットしてから終了する。
4. **入力境界防御と端末出力サニタイズ（Hardening）**
   * カスタム GIF および `config.toml` の読み込み時は非ブロッキングオープン（Unix `O_NONBLOCK`）と開いたファイル記述子に対する通常ファイル検証を行い、ディレクトリや FIFO・デバイス等の特殊ファイル指定によるハングおよび TOCTOU を防止する。
   * GIF デコード時にファイルサイズ上限（32 MiB）、キャンバス・フレーム最大寸法（4096 px）、最大フレーム数（1000）、累積生フレームピクセル上限（64M px）、および合成キャンバス総ピクセル上限（128M px）を設け、GIF Decompression Bomb によるメモリ・CPU 枯渇を防ぐ。同様に `config.toml` にはサイズ上限（256 KiB）と TOML ネスト深さ上限（64 段）を設ける。
   * フッターのステータステキスト（コマンド表示名・`log_rules` ラベル等）および OSC 通知ペイロードでは、7-bit ESC / 8-bit C1 エスケープシーケンス、制御文字、Unicode BiDi 制御文字、不正 UTF-8 バイトを単一パスで除去し、改行・タブを単一空白へ正規化することで、端末エスケープシーケンス注入およびフッターの行追跡崩れを防止する。

---

## 6. 今後の拡張アイデア（Backlog）
（v2.2 計画時の主要バックログ項目 — `long_running`・Sixel / Kitty レンダラー・ログ内キーワード検知 — はすべて Phase 4〜6 で実装済み。）

---

## 7. 技術スタック・採用ライブラリ・ライセンス方針

日常のコマンド実行のたびに呼び出されるラッパーツールであるため、**「外部依存の最小化・バイナリサイズの軽量化・高速な起動」** を最優先とした技術選定を行う。

### 7.1 コア技術スタック

| カテゴリ | 採用技術・仕様 | 備考・選定理由 |
| :--- | :--- | :--- |
| **言語・ランタイム** | Go 1.27+（`go.mod` 準拠、現在 `1.27.5`） | シングルバイナリ配布、ゴルーチンによる非同期I/O・描画ループ制御に最適。 |
| **CLIフラグ解析** | 標準 `flag` パッケージ | 外部依存を増やさず、`init` / `preview` / `doctor` や `--` セパレータの解析を軽量・高速に処理する。 |
| **設定フォーマット** | TOML (`config.toml`) | 視認性が高く、コマンド別・ステート別の階層構造を直感的に記述できる。 |
| **設定配置規約** | XDG Base Directory 準拠 | デフォルトパスは `~/.config/anim-runner/config.toml`（`$XDG_CONFIG_HOME` 優先）。 |
| **静的解析 / 脆弱性検査** | `golangci-lint` / `govulncheck` / CodeQL | GitHub Actions で PR / Push 時に静的解析・既知脆弱性検査・CodeQL セキュリティ解析を自動実行（Dependabot で依存を週次更新）。 |
| **ビルド・リリース** | GoReleaser (v2) + GitHub Actions | タグPushをトリガーに 6 ターゲット（Linux / macOS / Windows × `amd64` / `arm64`）のクロスコンパイル（`-trimpath -mod=readonly`）とリリース作成・パッケージマニフェスト更新を自動化。 |
| **インストール導線** | Homebrew / Scoop / `go install` / GitHub Releases | `brew install --cask 138nono/tap/anim-runner`、`scoop install 138nono/anim-runner`、`go install github.com/138nono/anim-runner/cmd/anim-runner@latest`、およびリリースアーカイブ配布に対応。 |

### 7.2 採用ライブラリとライセンス一覧

TUIフレームワークは使用せず、ANSIエスケープシーケンスの直接制御と最小限のライブラリで構成する。すべて寛容なライセンス（BSD-3-Clause / MIT）であり、コピーレフト汚染のリスクはない。

| 用途 | パッケージ名 | 種別 | ライセンス | 役割 |
| :--- | :--- | :--- | :--- | :--- |
| **CLI引数・実行制御** | `flag`, `os/exec`, `os/signal`, `syscall` | 標準 | BSD-3-Clause | フラグ解析、Passthrough 実行、シグナル転送、Exit Code制御。 |
| **PTY 制御** | `github.com/creack/pty` | 外部 | MIT | Managed Mode における Linux PTY 起動とウィンドウサイズ同期（`SIGWINCH`）。 |
| **GIFデコード・合成** | `image/gif`, `image/draw` | 標準 | BSD-3-Clause | GIFフレーム解析および Disposal（差分フレーム合成）処理。 |
| **アセット同梱** | `embed` | 標準 | BSD-3-Clause | デフォルトGIFファイルをバイナリへ直接埋め込む。 |
| **画像リサイズ** | `golang.org/x/image/draw` | 準標準 | BSD-3-Clause | ターミナル幅に合わせた画像縮小（`NearestNeighbor` / `BiLinear`）。 |
| **TTY判定・画面幅取得** | `golang.org/x/term` | 準標準 | BSD-3-Clause | パイプ・裏実行時の自動バイパス判定（`IsTerminal`）と端末サイズ取得。 |
| **端末ピクセルサイズ・Windows ConPTY 制御** | `golang.org/x/sys/unix`, `golang.org/x/sys/windows` | 準標準 | BSD-3-Clause | Unix `TIOCGWINSZ` による 1 セルあたりピクセル寸法取得（Sixel / Kitty 描画用）、および Windows ConPTY・コンソール VT/入力モード・Job Object 制御（追加の外部依存なし）。 |
| **文字幅計算** | `github.com/mattn/go-runewidth` | 外部 | MIT | 日本語や絵文字を含むステータステキストの表示セル幅計算（描画崩れ防止）。 |
| **TOMLパーサー** | `github.com/BurntSushi/toml` | 外部 | MIT | `config.toml` の読み込みと構造体マッピング。 |

### 7.3 OSS公開・ライセンス管理方針

* **プロジェクトのライセンス（ソースコード）**: **MIT License**
  * リポジトリ直下に `LICENSE` ファイルを配置する。
* **サードパーティライセンス表記**:
  * `google/go-licenses` 等を用い、依存ライブラリのライセンス一覧（`THIRD_PARTY_NOTICES`）をリリースアーカイブに同梱する。
* **同梱アセット（デフォルトGIF）およびデモGIFのライセンス・権利管理**:
  * `//go:embed` でバイナリに同梱するデフォルトGIF（`assets/default_*.gif`）およびそれを収録した README 用デモGIF（`docs/assets/demo.gif`）は、ソースコードとは分離して **CC BY-NC-ND 4.0**（非営利・改変禁止）として管理し、`assets/LICENSE` を配置する（リリースアーカイブにも同梱する）。
  * 同梱デフォルトGIFは作者のペットをモチーフに AI 生成ツールを用いて作成したオリジナルアセットであり、ルートの MIT License は適用されない。CC BY-NC-ND 4.0 に基づき商用利用・改変物の配布・クレジットなし再配布を禁止とし（GIF 単体抜き出しの自粛は非拘束のお願いとして記載）、純粋な MIT License でフォーク・商用再配布する場合はビルド前に `assets/` 配下の 4 つの GIF ファイルを同名の別ファイルへ差し替える（または削除のうえ `assets/embed.go` を修正する）とともに `docs/assets/demo.gif` と `assets/LICENSE` を削除する旨を README・`CONTRIBUTING.md`・`assets/LICENSE` に明記する。

---

## 8. ディレクトリ・パッケージ構成

7 つの責務（`runner`、`terminal`、`renderer`、`animation`、`state`、`config`、`shell`）および同梱アセット（`assets`）を明確に分離する。

```text
anim-runner/
├── .github/
│   ├── ISSUE_TEMPLATE/
│   │   ├── bug_report.yml          # バグ報告テンプレート（日英併記）
│   │   ├── feature_request.yml     # 機能要望テンプレート（日英併記）
│   │   └── config.yml              # Issue テンプレート設定（非公開脆弱性報告導線を含む）
│   ├── dependabot.yml              # Go モジュール・GitHub Actions の定期更新（Dependabot）
│   └── workflows/
│       ├── ci.yml                  # GitHub Actions CI（fmt / vet / test -race / lint / govulncheck / build / cross-build / goreleaser check）
│       ├── codeql.yml              # GitHub CodeQL 静的セキュリティ解析
│       └── release.yml             # タグ Push 時の GoReleaser 自動リリース（Homebrew / Scoop 連携対応）
├── assets/
│   ├── LICENSE                     # 同梱 GIF アセット専用ライセンス（CC BY-NC-ND 4.0）
│   ├── embed.go                    # //go:embed によるデフォルト GIF のバイナリ同梱
│   ├── default_running.gif         # デフォルト GIF（実行中）
│   ├── default_long_running.gif    # デフォルト GIF（長時間実行中）
│   ├── default_success.gif         # デフォルト GIF（成功時）
│   └── default_failure.gif         # デフォルト GIF（失敗時）
├── cmd/
│   └── anim-runner/
│       ├── main.go                 # エントリポイント、標準 flag 解析、モード分岐、ExitCode 返却
│       ├── doctor.go               # `anim-runner doctor` サブコマンド（端末・レンダラー・通知・設定診断）
│       ├── preview.go              # `anim-runner preview` サブコマンド
│       ├── signal_unix.go          # Unix 向けシグナル再送出・プレビュー端末監視
│       ├── signal_windows.go       # Windows 向けプレビュー端末リサイズ監視
│       └── signal_other.go         # その他プラットフォーム向けスタブ実装
├── internal/
│   ├── animation/                  # GIF デコード・入力境界/Bomb 検証・Disposal 合成・リサイズ
│   ├── config/                     # XDG 準拠 config.toml ロード・入力境界検証・コマンド/サブコマンドマッチング
│   ├── renderer/                   # マルチプロトコル（halfblock / sixel / kitty）プリベイク・ステータス合成
│   ├── runner/                     # Managed Mode（Unix PTY / Windows ConPTY）と Passthrough Mode の実行・シグナル・ExitCode 制御
│   ├── shell/                      # `anim-runner init bash/zsh/powershell` シェルフック生成
│   ├── state/                      # ステート定義・表示時間管理・ステータステキスト無害化・ログキーワード検知（LogMatcher）
│   └── terminal/                   # TTY 判定・DA1 端末問い合わせ・下部固定描画領域・オプトイン通知・端末復旧ガード
├── docs/
│   ├── architecture/
│   │   └── specification.md        # 要件定義・設計仕様書（本ファイル）
│   ├── assets/
│   │   └── demo.gif                # README 用動作デモ GIF（CC BY-NC-ND 4.0）
│   ├── config.example.toml         # config.toml の設定テンプレート
│   └── development.md              # 開発ガイド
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
