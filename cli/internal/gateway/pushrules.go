package gateway

import "strings"

// whyName: the refusal of a ref name that git check-ref-format refuses.
const whyName = "abox pushes only valid ref names (git check-ref-format)"

// whyEncoding: the refusal of a push in another Content-Encoding than gzip, as git's http-backend refuses a
// Content-Type (415). The host might decode what the gateway reads as it is.
const whyEncoding = "the gateway takes a push only gzipped (Content-Encoding gzip or x-gzip) or plain"

// pushEncoding: the push's body is gzipped (gzip or x-gzip, any case), and ok when it is gzipped or plain.
func pushEncoding(values []string) (gzipped, ok bool) {
	switch {
	case len(values) == 0:
		return false, true
	case len(values) == 1 && (strings.EqualFold(values[0], "gzip") || strings.EqualFold(values[0], "x-gzip")):
		return true, true
	}
	return false, false
}

// refBytes: the bytes no ref name holds, besides the control bytes.
const refBytes = " ~^:?*[\\"

// validRef: ref is a name git check-ref-format takes. No control byte, space or any of ~ ^ : ? * [ \ is in it.
// It holds no "..", no "@{", no empty part, no part that starts with a dot or ends in .lock, and it does not end in
// a dot. A host may read a name git refuses as another branch, so such a ref goes nowhere.
func validRef(ref string) bool {
	if ref == "@" || strings.Contains(ref, "..") || strings.Contains(ref, "@{") || strings.HasSuffix(ref, ".") {
		return false
	}
	for i := 0; i < len(ref); i++ {
		if c := ref[i]; c < 0x20 || c == 0x7f || strings.IndexByte(refBytes, c) >= 0 {
			return false
		}
	}
	parts := strings.Split(ref, "/")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || p[0] == '.' || strings.HasSuffix(p, ".lock") {
			return false
		}
	}
	return true
}
