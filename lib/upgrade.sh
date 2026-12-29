#!/usr/bin/env bash
# The upgrade's hand-over contract: an installed release's upgrader reads UPGRADE_API from the release being installed
# (life.UpgradeAPIOf) and hands over to that release's own `bin/abox upgrade` when it is
# at least its own, so migrations always come from the release being installed. Keep the line exactly as it is; bump the
# number only when the contract changes. Nothing sources this file.
# shellcheck disable=SC2034
UPGRADE_API=1
