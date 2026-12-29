package ext

import "strings"

// Images: the images m names (capabilities.docker.images), nil without them.
func (m *Manifest) Images() map[string]string {
	if m == nil || m.Capabilities == nil || m.Capabilities.Docker == nil {
		return nil
	}
	return m.Capabilities.Docker.Images
}

// ImageEnv: ABOX_IMAGE_NAME, a Compose extension's image NAME.
func ImageEnv(name string) string { return "ABOX_IMAGE_" + strings.ToUpper(name) }

func (m *Manifest) ImageRefs() []string {
	images := m.Images()
	out := make([]string, 0, len(images))
	for _, name := range sortedKeys(images) {
		out = append(out, images[name])
	}
	return out
}
