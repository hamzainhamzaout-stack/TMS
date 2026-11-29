package driver

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/cloudinary/cloudinary-go/v2/api/uploader"
)

// errUploadFailed is what clients see. The real reason is only logged, because
// it can include details about our Cloudinary account.
var errUploadFailed = errors.New("the file could not be uploaded, please try again")

// uploadFile uploads a file to Cloudinary and returns its URL. Always use it
// instead of calling Upload directly: Upload can return a nil error even when
// Cloudinary rejects the file, with the reason only in result.Error.
func (h *DriverHandler) uploadFile(ctx context.Context, file io.Reader, params uploader.UploadParams) (string, error) {
	result, err := h.cloudinary.Upload.Upload(ctx, file, params)
	switch {
	case err != nil:
	case result.Error.Message != "":
		err = fmt.Errorf("cloudinary rejected the file: %s", result.Error.Message)
	case result.SecureURL == "":
		err = errors.New("cloudinary returned no URL")
	default:
		return result.SecureURL, nil
	}
	h.logger.Error("upload failed", "error", err)
	return "", errUploadFailed
}
