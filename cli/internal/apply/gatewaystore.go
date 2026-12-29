package apply

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// personsCredentials reads the person's ~/.git-credentials at path (no link followed), to keep its other lines when
// the gateway's line changes. A missing file is empty. A link, a pipe or a device holds nothing abox keeps, so it is
// empty too. A file too large to read is an error, so nothing of the person's is lost.
func personsCredentials(home *sys.Home, path string) ([]byte, error) {
	data, err := home.ReadRegularLimit(path, box.GatewayCredentialsMax)
	switch {
	case err == nil:
		return data, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case errors.Is(err, sys.ErrTooLarge):
		return nil, fmt.Errorf("%s is larger than %d bytes, so abox cannot keep its lines", path, box.GatewayCredentialsMax)
	}
	if info, lerr := home.Lstat(path); lerr == nil && !info.Mode().IsRegular() {
		return nil, nil
	}
	return nil, err
}
