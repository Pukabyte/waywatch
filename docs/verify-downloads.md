# Check that a download is genuine

Every release after 0.1.0-beta.40 is signed. The signature (a GitHub artifact
attestation) shows that a file or image was built by the release workflow of
`TaakoOfficial/waywatch`, from which commit, and that it was not changed since.
Checking is optional. It needs the [GitHub CLI](https://cli.github.com/),
signed in with any GitHub account.

## Container images

```sh
gh attestation verify oci://ghcr.io/taakoofficial/waywatch:<version> --repo TaakoOfficial/waywatch
gh attestation verify oci://ghcr.io/taakoofficial/waywatch-agent:<version> --repo TaakoOfficial/waywatch
```

`<version>` is the image tag you run, without a leading `v`.

## Agent programs for Windows and macOS

```sh
gh attestation verify waywatch-agent-v<version>-windows-amd64.exe --repo TaakoOfficial/waywatch
```

Success ends with `Verification succeeded!`. Any other result means the file is
not the one that was released: delete it and download it again from the
[release page](https://github.com/TaakoOfficial/waywatch/releases).

`SHA256SUMS` on the release page also finds a damaged download:
`sha256sum --ignore-missing -c SHA256SUMS`.

This is not an operating system signature: Windows and macOS still warn about
an unknown publisher.

## What is inside (SBOM)

An SBOM lists every component and its version, so a scanner can tell whether a
known vulnerability affects you.

- Agent programs: `waywatch-agent-v<version>.spdx.json` on the release page.
- Images: stored with the image. Read it with
  `docker buildx imagetools inspect ghcr.io/taakoofficial/waywatch:<version> --format '{{ json .SBOM }}'`.
