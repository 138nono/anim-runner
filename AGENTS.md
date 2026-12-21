# AGENTS.md

本ファイルは、`anim-runner` リポジトリにおける設計・実装・テスト・Git 運用のルールを定めます。人間および AI 開発ツール（Antigravity / pi によるローカル LLM 等）はこの方針に従って作業してください。

設計仕様の正本は [`docs/architecture/specification.md`](docs/architecture/specification.md) です。

## 1. プロジェクトの基本方針

- Go の標準的な設計・命名規則に従う。
- パッケージごとの責務を明確にする。
- 不要な抽象化や外部依存を避ける（日常コマンドのラッパーとして軽量性・高速起動を重視する）。
- エラーを適切に処理し、握り潰さない。
- 並行処理ではデータ競合（Data Race）とゴルーチンリークを常に考慮する。

## 2. アーキテクチャ上の制約

- `runner`、`terminal`、`renderer`、`animation`、`state`、`config`、`shell` の責務を分離する。
- Managed Mode（アニメーション描画を伴う制御実行）と Passthrough Mode（非 TTY・パイプ・リダイレクト・対話型コマンド等の素通し実行）を明確に分離する。
- Renderer の失敗によって子プロセスの実行を不必要に妨げない。
- 子プロセスの終了コード（Exit Code）と標準入出力の透過性を可能な限り維持する。
- ターミナル復旧（カーソル再表示 `\x1b[?25h`・ANSI 属性リセット `\x1b[0m` 等）は `SIGINT` / `SIGTERM` を含めベストエフォートで確実に実装する。
- PTY、シグナル、端末制御は Linux（WSL2 Ubuntu）固有の挙動を考慮する。
- デフォルト GIF のバイナリ同梱（`//go:embed`）や XDG Base Directory 準拠の設定配置（`~/.config/anim-runner/config.toml`）など、[`docs/architecture/specification.md`](docs/architecture/specification.md)（v2.2）の要件を尊重する。

## 3. テスト方針

- 意味のある変更には必ずテストを追加する。
- コミット・完了前に以下を実行する：
  - `gofmt` を実行する（差分ゼロを確認する）。
  - `go vet ./...` を実行する。
  - `go test ./...` を実行する。
  - 静的解析として `golangci-lint run`（または `make check`）を実行する。
- 並行処理に関わる変更では `go test -race ./...`（`make test-race`）を実行する。
- PTY とシグナル関連の挙動は Linux（WSL2 Ubuntu）環境で実機検証する。
- Windows Terminal との互換性（TrueColor、ハーフブロック文字、スクロール・履歴維持、リサイズ、中断復旧等）をユニットテストだけで保証したと判断しない。

## 4. 設計変更ルール

- 設計仕様書（`docs/architecture/specification.md`）に記載されたアーキテクチャを勝手に変更しない。
- 仕様と実装に矛盾がある場合は、実装を進める前に報告し、判断を仰ぐ。
- アーキテクチャを変更する場合は、理由・代替案・影響範囲を提示する。
- 承認された仕様変更は必ず設計書にも反映する。

## 5. Git 運用ルール

- ブランチ運用は **軽量 GitHub Flow（GitHub Issue は PR 必須）** とする：
  - **GitHub Issue に紐づく作業は、変更規模・内容（ドキュメント修正や軽微な修正を含む）に関わらず必ずトピックブランチを作成し、Pull Request 経由で CI・レビューを経て `main` へマージする。**
    - Issue 対応で `main` へ直接コミット＆Push したり、`gh issue close` や直コミットメッセージの `Closes #N` でレビュー前にクローズしたりしない。
    - Issue との紐づけは PR 本文（同一リポジトリは `Closes #<N>`、他リポジトリ参照は `Refs <owner>/<repo>#<N>`）に記載し、PR マージによってクローズする。
  - Issue に紐づかないアドホックな小さな変更（typo・軽微なドキュメント修正等）は `main` ブランチへ直接コミット＆Push してよい。
  - Issue 外であっても中〜大きな変更（新機能追加・アーキテクチャ変更・複数パッケージにまたがる改修・実験的実装）は `feat/...` または `fix/...` などのトピックブランチを作成して作業し、Push 後に PR 経由で CI・レビューを経て `main` へマージする。
  - **セキュリティ脆弱性対応の例外フロー（非公開管理）**：
    - 悪用経路のあるセキュリティ脆弱性の調査・修正は、修正リリース前の情報露出を防ぐため **公開 Issue・公開トピックブランチ・公開 PR を作成しない**。
    - GitHub Security Advisories（Draft）およびその **Temporary Private Fork** 上で非公開に修正・レビューを進める（Temporary Private Fork では GitHub Actions が実行されないため、ローカルで `make check`・`make test-race`・`make build-cross` を必ず通過させる）。
    - 具体的な悪用経路を伴わない一般的な防御強化（Hardening）やポリシー・CI スキャン整備（`SECURITY.md` 追加等）は、通常の公開 Issue ＋ PR フローで進めてよい。
- タスクの完了時には、検証（`make check` 等）を通過させたうえで AI が適切に `git commit` および `git push`（PR が必要な場合は PR 作成まで。ユーザーからの明示指示なしにセルフマージしない）を実行する。
- 既存の変更や未コミットファイルを勝手に破棄・上書きしない。
- 小さくレビュー可能な変更単位を心がける。
