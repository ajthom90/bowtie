# Build versions

Every CI build gets its version from `.github/scripts/version.sh`, so a bare
version number only ever means a release.

| Build | Version | Docker tags |
|---|---|---|
| Tag `vX.Y.Z` (release) | `X.Y.Z` | `:X.Y.Z`, `:latest` |
| Push to `main`, manual run | `X.Y.(Z+1)-dev.<sha7>` | `:X.Y.(Z+1)-dev.<sha7>`, `:edge` |
| Pull request | `X.Y.(Z+1)-dev.<sha7>` | built, never pushed |

`X.Y.Z` for dev builds is the newest released heading in `CHANGELOG.md`
(`## [0.27.0] — …`). Bumping the patch makes the string a semver pre-release
of the next version, so `0.27.1-dev.abc1234` sorts after 0.27.0 and before
any later release, and the commit says exactly what was built. A pull
request uses its head commit, not GitHub's test merge commit.

Only `release.yml` publishes a release, and it refuses to run on anything but
a `vX.Y.Z` tag (a manual run must use `--ref vX.Y.Z`). Its image comes from
the same `docker.yml` that publishes `:edge` from `main`, so the release path
is exercised on every main push.

Formats that only take numbers keep their own dev numbering:

- **Windows / Xbox** (MSIX): dev builds are package version `0.0.<run>.0`,
  far below any Store release; file names carry the dev version
  (`bowtie-windows-0.27.1-dev.abc1234.msixbundle`).
- **Roku**: dev zips keep the committed manifest numbers; the artifact file
  is named `bowtie-roku-<dev version>.zip`.
- **Android**: CI only builds debug APKs (not published); release APKs are
  stamped from the tag in `release.yml`.
- **Apple**: Xcode Cloud versions builds in `ios/ci_scripts/ci_post_clone.sh`
  (marketing version from the tag or the newest CHANGELOG heading; build
  number from Xcode Cloud).
