# Security

## Report a vulnerability

Please report it in private, not in an issue: open the repository's **Security** tab on GitHub and choose **Report a
vulnerability**. Only the maintainer reads it.

Say which version you run (`abox version`), what an attacker can do, and the steps that show it. Leave out real keys and
the names of your repositories: test values are enough.

abox has one maintainer, so there is no promised time for an answer. A fix comes in a new release, and its notes name you
if you want that.

## What is supported

Only the newest release. abox is in alpha, and fixes are not carried back to older ones: update with `abox update`.

## What abox protects, and what it does not

[docs/security.md](docs/security.md) describes the accounts, the credentials and the limits. Some limits are known and are
not vulnerabilities. For example, an agent can use a project's secret on the hosts you allowed, without seeing it, and
everything on one box is one trust domain.
