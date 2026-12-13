package mt

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"
)

func TestDocumentRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "note.txt")
	const body = "the contents"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	bus := new(runner.Events)
	uploads, sends, downloads := 0, 0, 0
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.UploadSaveFilePartRequest:
			uploads++
			if string(r.Bytes) != body {
				return errors.New("wrong upload content")
			}
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		case *tg.MessagesSendMediaRequest:
			sends++
			media := r.Media.(*tg.InputMediaUploadedDocument)
			if r.Message != "caption" || !r.Silent || !media.ForceFile || media.Attributes[0].(*tg.DocumentAttributeFilename).FileName != "note.txt" || !strings.HasPrefix(media.MimeType, "text/") {
				t.Fatal(r)
			}
			out.(*tg.UpdatesBox).Updates = &tg.UpdateShortSentMessage{ID: 5}
		case *tg.MessagesGetMessagesRequest:
			m := privateMessage(5, "caption")
			m.Media = &tg.MessageMediaDocument{Document: &tg.Document{
				ID: 91, AccessHash: 123456, FileReference: []byte("opaque"), Size: int64(len(body)), MimeType: "text/plain",
				Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "../../outside.txt"}},
			}}
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{m}}
		case *tg.UploadGetFileRequest:
			downloads++
			loc := r.Location.(*tg.InputDocumentFileLocation)
			if loc.ID != 91 || loc.AccessHash != 123456 || string(loc.FileReference) != "opaque" {
				return errors.New("wrong file reference")
			}
			data := []byte(body)
			if downloads == 2 {
				data = data[:1]
			}
			out.(*tg.UploadFileBox).File = &tg.UploadFile{Type: &tg.StorageFileUnknown{}, Bytes: data}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	client.download = func(loc tg.InputFileLocationClass) *downloader.Builder {
		return downloader.NewDownloader().Download(client.api, loc)
	}
	r := chatRequest("message send", "@Alice")
	r.File, r.Text, r.Silent = path, "caption", true
	if res := runner.Execute(t.Context(), client, bus, r); !res.OK || res.Sent != 5 || uploads != 1 || sends != 1 {
		t.Fatal(res, uploads, sends)
	}
	r.File = dir
	if res := runner.Execute(t.Context(), client, bus, r); res.OK || uploads != 1 || sends != 1 {
		t.Fatal("sent a directory", res)
	}
	r = chatRequest("get", "@Alice")
	r.Message = 5
	res := runner.Execute(t.Context(), client, bus, r)
	encoded, _ := json.Marshal(res)
	if !res.OK || res.Message.Media.Name != "../../outside.txt" || strings.Contains(string(encoded), "123456") || strings.Contains(string(encoded), "b3BhcXVl") {
		t.Fatal(string(encoded))
	}
	r.Op, r.Output = "download", filepath.Join(dir, "saved.txt")
	if res := runner.Execute(t.Context(), client, bus, r); !res.OK || res.File != r.Output || res.Bytes != int64(len(body)) {
		t.Fatal(res)
	}
	if res := runner.Execute(t.Context(), client, bus, r); res.OK || downloads != 1 {
		t.Fatal("existing output", res)
	}
	if data, err := os.ReadFile(r.Output); err != nil || string(data) != body {
		t.Fatal(string(data), err)
	}
	if info, err := os.Stat(r.Output); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	r.Output = filepath.Join(dir, "partial.txt")
	if res := runner.Execute(t.Context(), client, bus, r); res.OK || downloads != 2 {
		t.Fatal("accepted a partial download", res)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatal("partial download left behind", files, err)
	}
}

func TestPhotoSizeAndExpiry(t *testing.T) {
	photo := &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 2, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoSizeProgressive{Type: "y", Sizes: []int{12, 34, 567}},
		&tg.PhotoSize{Type: "x", Size: 123},
	}}}
	info, location := media(photo)
	if info.Kind != "photo" || info.Size != 567 || location.(*tg.InputPhotoFileLocation).ThumbSize != "y" {
		t.Fatal(info, location)
	}
	photo.TTLSeconds = 20
	if _, loc := media(photo); loc != nil {
		t.Fatal("ephemeral photo became downloadable")
	}
}
