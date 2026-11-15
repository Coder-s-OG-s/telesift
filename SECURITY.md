# Security policy

## Reporting a vulnerability

**Please do not report security issues in public GitHub issues.**

Report them privately through GitHub: go to the repository's **Security** tab and choose **Report a vulnerability**. This opens a private advisory that only the maintainers can see.

Please include:

- a description of the issue and its impact,
- steps to reproduce it,
- the telesift version or commit you tested.

We aim to acknowledge reports within 3 business days and to keep you updated as we work on a fix. We will credit you in the advisory unless you prefer otherwise.

## Supported versions

telesift is pre-alpha and has no releases yet. Security fixes are made on the `main` branch.

## Scope

telesift reads configuration and telemetry metadata, such as dashboards, rules and query logs, and writes policy files. Issues of particular interest include:

- credentials or tokens for backends leaking into logs, reports or generated files,
- generated policies that drop telemetry the user did not approve,
- unsafe handling of untrusted input, such as dashboard JSON or query logs.
