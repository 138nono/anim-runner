# Contributing to anim-runner

[日本語](#日本語) | [English](#english)

---

## 日本語

`anim-runner` へのコントリビューションに関心をお持ちいただきありがとうございます！バグ報告、機能提案、ドキュメント改善、Pull Request のいずれも歓迎します。

### 1. バグ報告・機能要望

- 新しい Issue を作成する際は、`.github/ISSUE_TEMPLATE/` のテンプレート（**Bug Report / バグ報告** または **Feature Request / 機能要望**）をご利用ください（日本語・英語どちらでも記述できます）。
- バグ報告の際は、問題が発生する端末で `anim-runner doctor` を実行し、出力結果を添えていただけると原因調査がスムーズになります（個人情報や公開したくないパスが含まれる場合は事前にマスクしてください）。
- **セキュリティ脆弱性の報告**: 公開 Issue には投稿せず、[`SECURITY.md`](SECURITY.md) に記載の [Private Vulnerability Reporting](https://github.com/138nono/anim-runner/security/advisories/new) から非公開でご報告ください。

### 2. 開発環境とコマンド

必要なツール（Go・`golangci-lint v2.16.0`・GNU Make 等）のセットアップ詳細は [`docs/development.md`](docs/development.md) を参照してください。

主な開発コマンド:

```bash
make build        # bin/anim-runner をビルド
make test         # ユニットテストを実行
make test-race    # Race Detector 付きでテストを実行
make lint         # golangci-lint を実行
make fmt          # gofmt でフォーマット
make check        # gofmt 差分チェック / go vet / test / golangci-lint を一括実行
make build-cross  # linux / darwin / windows (amd64 / arm64) の 6 ターゲットクロスビルド検証
```

### 3. ブランチ・Pull Request ルール

- `main` ブランチから用途に応じたトピックブランチを作成してください（例: `feat/...`, `fix/...`, `docs/...`, `chore/...`）。
- 意味のある変更には必ずテストを追加してください。
- PR 作成前に `make check` を通し、並行処理・PTY・シグナル・OS 固有処理に関わる変更ではあわせて `make test-race` と `make build-cross` を実行してください。
- 小さくレビューしやすい変更単位を心がけてください。
- 関連する GitHub Issue がある場合は、PR 本文に `Closes #<Issue番号>` を記載してください。
- アーキテクチャや大きな仕様変更（[`docs/architecture/specification.md`](docs/architecture/specification.md) に影響するもの）を行う場合は、実装前に Issue で方針をご相談ください。承認された仕様変更は設計仕様書にも反映します。

### 4. ライセンス方針（重要）

本リポジトリは、**ソースコード** と **同梱 GIF アセット** でライセンスを分離して管理しています。

- **ソースコード**: [MIT License](LICENSE)
  - 本リポジトリへ提出されたソースコードおよびドキュメントのコントリビューションは、MIT License の下で公開されることに同意したものとみなします。
- **同梱 GIF アセットおよびデモ GIF（`assets/*.gif`, `docs/assets/demo.gif`）**: [CC BY-NC-ND 4.0](assets/LICENSE)（非営利・改変禁止）
  - これらの GIF は作者のペットをモチーフにしたオリジナルアセットであり、ルートの MIT License は適用されません。
  - **商用利用（NC）・改変物の配布（ND）・クレジットなし再配布（BY）は禁止**されています。PR での無断改変・差し替えは行わないでください。新しいアセットの追加等が必要な場合は事前に Issue でご相談ください。

### 5. 関連ドキュメント

- [セキュリティポリシー (`SECURITY.md`)](SECURITY.md)
- [開発ガイド (`docs/development.md`)](docs/development.md)
- [要件定義・設計仕様書 (`docs/architecture/specification.md`)](docs/architecture/specification.md)
- [設計・テスト・Git 運用ルール (`AGENTS.md`)](AGENTS.md)

---

## English

Thank you for your interest in contributing to `anim-runner`! Bug reports, feature suggestions, documentation improvements, and pull requests are all welcome.

### 1. Bug Reports & Feature Requests

- Please use the templates under `.github/ISSUE_TEMPLATE/` (**Bug Report** or **Feature Request**) when opening an issue. Both English and Japanese are welcome.
- For bug reports, running `anim-runner doctor` in the affected terminal and pasting its output helps diagnose terminal/renderer/config issues much faster (please review and redact any sensitive paths or values before posting).
- **Security Vulnerabilities**: Please do **not** open a public Issue. Report vulnerabilities privately via [Private Vulnerability Reporting](https://github.com/138nono/anim-runner/security/advisories/new) as described in [`SECURITY.md`](SECURITY.md).

### 2. Development Setup & Commands

See [`docs/development.md`](docs/development.md) (Japanese) for full tooling details (Go version matching `go.mod`, `golangci-lint v2.16.0`, GNU Make, etc.).

Common development commands:

```bash
make build        # Build bin/anim-runner
make test         # Run unit tests
make test-race    # Run unit tests with the race detector
make lint         # Run golangci-lint
make fmt          # Format all Go files with gofmt
make check        # Run gofmt check, go vet, go test, and golangci-lint
make build-cross  # Verify cross-compilation across linux/darwin/windows (amd64/arm64)
```

### 3. Branching & Pull Request Guidelines

- Branch off the latest `main` using a descriptive topic branch name (e.g., `feat/...`, `fix/...`, `docs/...`, `chore/...`).
- Add unit tests for meaningful behavioral changes.
- Run `make check` before opening a PR; also run `make test-race` and `make build-cross` for concurrency, PTY/signal, or platform-specific changes.
- Keep pull requests focused and easy to review.
- Link related GitHub Issues in the PR body using `Closes #<issue-number>`.
- For architectural or major specification changes affecting [`docs/architecture/specification.md`](docs/architecture/specification.md), please discuss the design in an Issue first and update the specification alongside approved changes.

### 4. Licensing Policy (Important)

This repository separates the licenses of **source code** and **bundled GIF assets**:

- **Source code**: [MIT License](LICENSE)
  - By submitting a pull request with code or documentation changes, you agree that your contribution will be licensed under the MIT License.
- **Bundled GIF assets & demo GIF (`assets/*.gif`, `docs/assets/demo.gif`)**: [CC BY-NC-ND 4.0](assets/LICENSE) (Attribution-NonCommercial-NoDerivatives)
  - These GIFs are original assets based on the author's pet and are **not** covered by the root MIT License.
  - **Commercial use (NC), distribution of derivative works (ND), and redistribution without attribution (BY) are prohibited.** Do not modify or replace these files in pull requests without prior discussion in an Issue.

### 5. Related Documentation

- [Security Policy (`SECURITY.md`)](SECURITY.md)
- [Development Guide (`docs/development.md`)](docs/development.md)
- [Architecture Specification (`docs/architecture/specification.md`)](docs/architecture/specification.md)
- [Engineering & Git Guidelines (`AGENTS.md`)](AGENTS.md)
