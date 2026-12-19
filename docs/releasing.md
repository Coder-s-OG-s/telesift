# Releasing telesift

Releases are built by [GoReleaser](https://goreleaser.com) from a version tag. Maintainers cut them; see [MAINTAINERS.md](../MAINTAINERS.md).

## Cut a release

1. Make sure `main` is green and the milestone for the version is closed or moved on.
2. Tag the commit and push the tag:

   ```bash
   git switch main && git pull
   git tag -a v0.0.1 -m "telesift v0.0.1"
   git push origin v0.0.1
   ```

3. The **Release** workflow (`.github/workflows/release.yml`) builds Linux, macOS and Windows binaries for amd64 and arm64, and publishes a GitHub release with the archives and `checksums.txt`.
4. Check the release page, then download one archive and run `telesift version`. It prints the tag, the commit and the build date.

A tag with a suffix, such as `v0.1.0-rc.1`, is published as a pre-release.

## Try it without publishing

With [GoReleaser v2](https://goreleaser.com/install/) installed:

```bash
make release-snapshot
```

This builds every target into `dist/` with a snapshot version and publishes nothing.

## Config changes

`.goreleaser.yaml` is checked on every pull request by the **Release config** job, so a broken config fails CI before it can break a release.
