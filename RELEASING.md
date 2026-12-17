# Releasing mergetop

Before the first release, the maintainer must create a token with **Contents: Read and
write** access to `gregmushen/homebrew-tap` and save it as the repository
Actions secret `HOMEBREW_TAP_TOKEN` in `gregmushen/mergetop`. Store the value
only in GitHub Actions secrets.

A pushed `v*` tag triggers the [release workflow](.github/workflows/release.yml).
GoReleaser publishes Darwin and Linux archives for arm64 and amd64 with
checksums, then updates the `mergetop` formula in the tap.
