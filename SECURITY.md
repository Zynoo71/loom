# Security

Loom holds your provider API keys, so we treat security reports seriously.

## Reporting a vulnerability

Please do not open a public issue. Report it privately through
[Report a vulnerability](https://github.com/Zynoo71/loom/security/advisories/new)
on GitHub, with steps to reproduce and the version you saw it in
(`loom version`).

We aim to reply within a week.

## How we handle it

1. We confirm and fix the issue in a private security advisory.
2. The fix ships in a new release whose notes say only that it contains
   security fixes and that updating is recommended.
3. Once most users have updated, we publish the advisory with the details,
   and credit you unless you prefer otherwise.

Only the latest release receives security fixes.

## Releasing a security fix

Prepend the notice to the generated notes when releasing:

```sh
NOTES="This release contains security fixes; updating is recommended.

$(scripts/release-notes.sh v0.1.5)" VERSION=0.1.5 PUBLISH=1 scripts/release.sh
```
