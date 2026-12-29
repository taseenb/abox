# example-tool

An example extension: a release binary that is not a Debian package, downloaded from an `https://` URL for each
architecture the box may have (`amd64`, `arm64`) and checked against its SHA-256 (the box refuses any other file),
placed under `/opt/abox/tools/example-tool/` with mode `0755`, and put first on the agents' PATH. The version is in the
path, so an update to 1.1.0 places the new binary beside the old one and removes the old one.

To make one: take the release's two assets' URLs, and their SHA-256 (`sha256sum FILE`, or the release's checksums file).
The URLs and hashes here are placeholders: the download does not exist.
