package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"github.com/creght-dev/creght-cli/internal/creght"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func runUpload(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printUploadUsage()
		return nil
	}

	fs := flag.NewFlagSet("upload", flag.ContinueOnError)
	siteID := fs.String("site_id", "", "project_id/site_id")
	filePath := fs.String("file", "", "local file path")
	name := fs.String("name", "", "uploaded file name")
	mimeType := fs.String("mimetype", "", "file MIME type")
	cacheControl := fs.String("cache-control", "", "Cache-Control metadata for uploaded object")
	noCompress := fs.Bool("no-compress", false, "upload images as they are")
	private := fs.Bool("private", false, "upload as a private file and print its id")
	jsonOut := fs.Bool("json", false, "print upload metadata as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("upload does not accept positional arguments; use --file=<path>")
	}
	if strings.TrimSpace(*filePath) == "" {
		return fmt.Errorf("--file is required")
	}
	if *private && strings.TrimSpace(*cacheControl) != "" {
		return fmt.Errorf("--cache-control does not apply to --private files; their links are signed per request")
	}

	projectID, realSiteID, err := parseSiteRef(*siteID)
	if err != nil {
		return err
	}

	body, err := os.ReadFile(*filePath)
	if err != nil {
		return fmt.Errorf("read %s: %w", *filePath, err)
	}
	if len(body) == 0 {
		return fmt.Errorf("file is empty: %s", *filePath)
	}

	uploadName := strings.TrimSpace(*name)
	if uploadName == "" {
		uploadName = filepath.Base(*filePath)
	}
	resolvedMIME := strings.TrimSpace(*mimeType)
	originalSize := len(body)
	// An explicit name or type is a promise about the result, so leave the file alone.
	if !*noCompress && resolvedMIME == "" && strings.TrimSpace(*name) == "" {
		if n, m, b, ok := compressImage(uploadName, body); ok {
			fmt.Fprintf(os.Stderr, "Compressed %s: %s -> %s (%s). The local file is unchanged; use --no-compress to upload the original.\n",
				uploadName, formatUploadSize(len(body)), formatUploadSize(len(b)), n)
			uploadName, resolvedMIME, body = n, m, b
		}
	}
	if resolvedMIME == "" {
		resolvedMIME = detectMIMEType(*filePath, body)
	}

	hash, err := qetagHash(body)
	if err != nil {
		return err
	}

	client, _, err := clientFromConfig()
	if err != nil {
		return err
	}

	if *private {
		return uploadPrivateFile(ctx, client, projectID, realSiteID, creght.PrivateFilePreUploadRequest{
			FileName: uploadName,
			Hash:     hash,
			Mimetype: resolvedMIME,
			Size:     len(body),
		}, body, *jsonOut)
	}

	pre, err := client.PreUploadSiteAsset(ctx, projectID, realSiteID, creght.AssetPreUploadRequest{
		FileName:     uploadName,
		Hash:         hash,
		Mimetype:     resolvedMIME,
		Size:         len(body),
		From:         "user",
		CacheControl: strings.TrimSpace(*cacheControl),
	})
	if err != nil {
		return err
	}

	if !pre.HashExist {
		if strings.TrimSpace(pre.PresignedURL) == "" {
			return fmt.Errorf("upload presigned URL is empty")
		}
		if err := putPresignedObject(ctx, pre.PresignedURL, resolvedMIME, strings.TrimSpace(*cacheControl), body); err != nil {
			return err
		}
		if err := client.AckS3FileUpload(ctx, pre.ID); err != nil {
			return err
		}
	}

	if pre.Storage != nil && strings.TrimSpace(pre.Storage.Notice) != "" {
		fmt.Fprintln(os.Stderr, pre.Storage.Notice)
	}

	if *jsonOut {
		out := map[string]any{
			"file_url":   pre.FileURL,
			"file_path":  pre.FilePath,
			"hash_exist": pre.HashExist,
		}
		if len(body) != originalSize {
			out["size"], out["original_size"] = len(body), originalSize
		}
		if pre.Storage != nil {
			out["storage"] = pre.Storage
		}
		return printJSON(out)
	}
	if strings.TrimSpace(pre.FileURL) != "" {
		fmt.Println(pre.FileURL)
		return nil
	}
	return nil
}

func uploadPrivateFile(ctx context.Context, client *creght.Client, projectID, siteID string, req creght.PrivateFilePreUploadRequest, body []byte, jsonOut bool) error {
	pre, err := client.PreUploadPrivateFile(ctx, projectID, siteID, req)
	if err != nil {
		return err
	}
	if pre.ID == "" {
		return fmt.Errorf("private file id is empty")
	}
	if !pre.Existed {
		if strings.TrimSpace(pre.PresignedURL) == "" {
			return fmt.Errorf("upload presigned URL is empty")
		}
		if err := putPresignedObject(ctx, pre.PresignedURL, req.Mimetype, "", body); err != nil {
			return err
		}
		if err := client.AckPrivateFile(ctx, projectID, siteID, pre.ID); err != nil {
			return err
		}
	}
	if jsonOut {
		return printJSON(map[string]any{"id": pre.ID, "private": true, "existed": pre.Existed})
	}
	fmt.Println(pre.ID)
	return nil
}

func printUploadUsage() {
	fmt.Println(`creght upload

Usage:
  creght upload --site_id=<project_id>/<site_id> --file=./image.png
  creght upload --site_id=<project_id>/<site_id> --file=./image.png --name=hero.png --json
  creght upload --site_id=<project_id>/<site_id> --file=./contract.pdf --private

Options:
  --file          Local file path to upload.
  --name          Optional uploaded file name. Defaults to the local base name.
  --mimetype      Optional MIME type. Defaults to file extension or content detection.
  --cache-control Optional Cache-Control metadata for the uploaded object.
  --no-compress   Upload images as they are. By default JPEG and PNG files over
                  300 KB are re-encoded at the same dimensions when that makes
                  them clearly smaller; an opaque PNG may become a JPEG. Passing
                  --name or --mimetype turns this off too.
  --private       Upload a file that must not be public. Prints a file id, not a URL.
  --json          Print upload metadata as JSON instead of only the public URL.

The command uploads to the site's asset flow and prints the public file URL by
default. Use that URL directly from site code. The JSON output adds file_path
(the storage path behind the URL) and hash_exist (true when the same content was
already uploaded and only the record was created).

Without --private anyone who has the URL can open the file. For content behind
a password, sign-in or payment use --private: the file has no public URL, and
the site's Func exchanges the id for a short-lived link with
ctx.files.signUrls([id]) after checking the visitor.`)
}

func formatUploadSize(n int) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", n>>10)
}

func detectMIMEType(path string, body []byte) string {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != "" {
		if typ := mime.TypeByExtension(ext); typ != "" {
			return typ
		}
	}
	return http.DetectContentType(body)
}

func putPresignedObject(ctx context.Context, rawURL string, mimeType string, cacheControl string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, rawURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create upload request: %w", err)
	}
	req.Header.Set("Content-Type", mimeType)
	if strings.TrimSpace(cacheControl) != "" {
		req.Header.Set("Cache-Control", strings.TrimSpace(cacheControl))
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("upload file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("upload file: status %d", resp.StatusCode)
	}

	return nil
}
