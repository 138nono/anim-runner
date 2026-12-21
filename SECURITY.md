# Security Policy

[日本語](#日本語) | [English](#english)

---

## 日本語

`anim-runner` のセキュリティ向上にご協力いただきありがとうございます。本ドキュメントでは、サポート対象バージョンおよび脆弱性の非公開報告手順を定めます。

### 1. サポート対象バージョン

セキュリティ修正は最新のマイナーリリース系列に対して提供されます。報告前に最新リリースで再現するかご確認ください。

| バージョン | サポート状況 |
| :--- | :--- |
| `0.4.x`（最新リリース系列） | サポート対象 |
| `< 0.4.0` | サポート終了 |

### 2. 脆弱性の報告方法（非公開）

**セキュリティ上の脆弱性を公開の GitHub Issue、Pull Request、Discussions 等に投稿しないでください。**

脆弱性またはその疑いがある挙動を発見された場合は、GitHub の **Private Vulnerability Reporting** から非公開でご報告ください：

- **非公開報告フォーム**: https://github.com/138nono/anim-runner/security/advisories/new

調査を迅速に進めるため、可能な範囲で以下の情報を含めてください：

- 影響を受ける `anim-runner` のバージョン（`anim-runner --version`）および OS・シェル・ターミナル環境
- 問題の概要と想定される影響範囲
- 最小限の再現手順・設定例（`config.toml` 等）または概念実証（PoC）

### 3. 対応プロセス

1. **受領とトリアージ**: 報告内容を確認し、再現性と影響範囲を評価します。
2. **非公開での修正・検証**: GitHub Security Advisories の Draft Advisory および Temporary Private Fork 上で修正パッチとテストを作成します。
3. **リリースと公開**: 修正を含むパッチバージョンをリリースしたのち、Security Advisory を公開します（ご希望に応じて報告者のクレジットを記載します）。

### 4. 脅威モデルと対象スコープの補足

`anim-runner` はユーザー自身の権限で動作するローカル CLI ラッパー（非 setuid バイナリ・非ネットワークサーバー）です。

- **仕様通りの動作（対象外）**: ユーザー自身が CLI 引数として明示的に指定したコマンドやスクリプトがそのまま実行されること自体、および子プロセス自身が同一 TTY 上へ出力する通常のエスケープシーケンスの透過。
- **報告対象となる主な例**:
  - シェル統合スクリプト（`anim-runner init bash|zsh|powershell`）における意図しないコマンド評価・インジェクション
  - `anim-runner` 自身が生成・描画するフッターや通知を介した端末エスケープシーケンス注入
  - 細工された入力ファイル（GIF 等）のデコードによる異常なメモリ枯渇（Decompression Bomb）やクラッシュ
  - ビルド・リリースパイプライン（GitHub Actions / GoReleaser 等）におけるサプライチェーン上の脆弱性

---

## English

Thank you for helping keep `anim-runner` and its users safe. This document outlines our supported versions and how to report security vulnerabilities privately.

### 1. Supported Versions

Security updates are provided for the latest minor release series. Please verify whether the issue reproduces on the latest release before reporting.

| Version | Supported |
| :--- | :--- |
| `0.4.x` (latest release series) | Yes |
| `< 0.4.0` | No |

### 2. Reporting a Vulnerability (Privately)

**Please do NOT report security vulnerabilities through public GitHub Issues, Pull Requests, or Discussions.**

Instead, please submit a report privately via GitHub **Private Vulnerability Reporting**:

- **Private Advisory Form**: https://github.com/138nono/anim-runner/security/advisories/new

To help us triage and reproduce the issue quickly, please include as much of the following information as possible:

- Affected `anim-runner` version (`anim-runner --version`), OS, shell, and terminal emulator
- A clear description of the vulnerability and its potential impact
- Minimal steps to reproduce, relevant `config.toml` settings, or a proof-of-concept

### 3. Disclosure & Remediation Process

1. **Acknowledgment & Triage**: We review the report, confirm reproducibility, and assess severity.
2. **Private Fix & Verification**: Fixes and regression tests are developed privately within a GitHub Security Advisory Temporary Private Fork.
3. **Release & Advisory Publication**: Once a patched release is published, we publish the GitHub Security Advisory (with reporter credit unless anonymity is requested).

### 4. Threat Model & Scope Notes

`anim-runner` is a local CLI wrapper running with the invoking user's own privileges (neither a setuid binary nor a network service).

- **Intended behavior (Out of Scope)**: Executing the exact command and arguments explicitly supplied by the user, or passing through standard terminal output emitted directly by the wrapped child process on the same TTY.
- **In Scope**:
  - Unintended command evaluation or injection in generated shell integration hooks (`anim-runner init bash|zsh|powershell`)
  - Terminal escape sequence injection introduced via `anim-runner`'s own footer status rendering or notification formatting
  - Denial-of-service / uncontrolled memory exhaustion (e.g., GIF decompression bombs) when decoding malformed inputs
  - Supply-chain vulnerabilities in CI/CD or release workflows
