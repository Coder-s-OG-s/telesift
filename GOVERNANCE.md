# Governance

This document describes how telesift is run. It will change as the project grows; changes to it follow the process for significant decisions below.

## Principles

- **Open:** discussions and decisions happen in public, in issues and pull requests.
- **Vendor-neutral:** no company gets special treatment in the core. Vendor integrations are plug-ins with equal standing.
- **Safety first:** a change that could make telesift recommend cutting telemetry someone depends on needs extra review.

## Roles

**Contributors** are anyone who opens an issue, reviews a pull request or contributes code or docs.

**Reviewers** are contributors trusted to review pull requests in an area of the code. A maintainer can nominate a contributor after a history of good contributions.

**Maintainers** are listed in [MAINTAINERS.md](MAINTAINERS.md). They:

- review and merge pull requests,
- triage issues and set the roadmap,
- make releases,
- uphold the [Code of Conduct](CODE_OF_CONDUCT.md).

## Becoming a maintainer

A contributor can become a maintainer after sustained, high-quality contributions and reviews. An existing maintainer nominates them in a pull request that adds them to `MAINTAINERS.md`. The nomination passes if no maintainer objects within 7 days.

Maintainers who are inactive for 6 months may be moved to emeritus status after a discussion with them.

The project aims to have maintainers from at least two organizations before applying to the CNCF Sandbox.

## Decision making

- **Everyday changes** (bug fixes, new scanners, docs) use lazy consensus: a pull request merges once one maintainer approves it and no maintainer objects.
- **Significant decisions** (changes to this document, the project's scope, public interfaces in `pkg/`, or adding or removing maintainers) need an issue or pull request open for at least 7 days and approval from a majority of maintainers.
- If consensus can't be reached, maintainers vote. A simple majority of maintainers decides.

## Code of Conduct

All participants follow the [Code of Conduct](CODE_OF_CONDUCT.md).
