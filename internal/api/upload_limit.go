package api

import (
	"fmt"
	"io"
	"strings"

	"github.com/weborpanel/webor/internal/config"
)

// uploadMultipartMemory is the in-memory ceiling for a multipart form.
// Larger bodies spill to disk. This is not the deploy size cap.
const uploadMultipartMemory = 32 << 20

func siteUploadMax(site *config.Site) (int64, string) {
	if site == nil {
		return 0, ""
	}
	label := strings.TrimSpace(site.Limits.UploadMax)
	return config.ParseByteSize(label), label
}

func uploadLimitReader(r io.Reader, max int64) io.Reader {
	if max <= 0 {
		return r
	}
	return io.LimitReader(r, max+1)
}

func uploadTooBig(n, max int64) bool {
	return max > 0 && n > max
}

func uploadLimitMessage(label string) string {
	label = strings.TrimSpace(label)
	if label == "" {
		return "file exceeds upload limit"
	}
	return fmt.Sprintf("file exceeds upload limit (%s)", label)
}
