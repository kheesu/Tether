# Security Policy

## Supported Versions

Security fixes are applied only to the **latest release**. Older releases are not backported.

| Version | Supported |
|---|---|
| Latest release | Yes |
| Earlier releases | No |

## Reporting a Vulnerability

**Please do not open a public GitHub issue for security vulnerabilities.**

Report security issues privately using GitHub's **Private vulnerability reporting**:

- Go to the repository's **Security** tab → **Advisories** → **Report a vulnerability**, or open:
  `https://github.com/kheesu/Tether/security/advisories/new`

Please include as much of the following as you can:

- Affected component (Hub `tether-hub`, Node `tether-node`, Web, Desktop, or Android) and Tether version
- Clear reproduction steps or a minimal proof of concept
- Expected impact and any suggested remediation

Tether is maintained by one person on a best-effort basis. Reports are acknowledged as promptly as possible, and I will coordinate a fix and disclosure timeline with you before any public advisory.

## Security Model & Scope

Before reporting, please review the [Security Model](docs/wiki/Security.md) ([简体中文](docs/wiki/Security-zh.md)) to understand what Tether defends against and what is explicitly outside its threat model (for example, unsandboxed coding agents run as the local Node user by design, and any paired client device has full administrative control over the Hub).
