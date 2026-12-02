package files_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	files "github.com/aosanya/mwanachama-backend-files"
)

type flakyStore struct {
	files.ByteStore
	failDeletes bool
}

func (f *flakyStore) Delete(ctx context.Context, key string) error {
	if f.failDeletes {
		return errors.New("the store is down")
	}
	return f.ByteStore.Delete(ctx, key)
}

func newFlakyManager(t *testing.T) (files.FileManager, *flakyStore) {
	t.Helper()
	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	s, err := files.SpecFor("test")
	if err != nil {
		t.Fatal(err)
	}
	if err := files.Provision(db, s); err != nil {
		t.Fatal(err)
	}
	inner, err := files.NewDBStore(db, s)
	if err != nil {
		t.Fatal(err)
	}
	flaky := &flakyStore{ByteStore: inner}
	fm, err := files.NewFileManager(db, s, flaky)
	if err != nil {
		t.Fatal(err)
	}
	return fm, flaky
}

func fileWithVersions(t *testing.T, fm files.FileManager, folderID, name string, bodies ...string) (files.File, []files.Version) {
	t.Helper()
	ctx := context.Background()
	f, err := fm.CreateFile(ctx, files.File{FolderID: folderID, Name: name})
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	for _, body := range bodies {
		if _, err := fm.AddVersion(ctx, files.Version{FileID: f.ID, Content: []byte(body), UploadedBy: "actor-1"}); err != nil {
			t.Fatalf("AddVersion: %v", err)
		}
	}
	vs, err := fm.ListVersions(ctx, f.ID)
	if err != nil {
		t.Fatalf("ListVersions: %v", err)
	}
	return f, vs
}

func bytesAreHeld(store files.ByteStore, key string) bool {
	r, err := store.Get(context.Background(), key)
	if err != nil {
		return false
	}
	r.Close()
	return true
}

func TestDeletingAFileRemovesItsRecordEveryVersionAndEveryVersionsBytes(t *testing.T) {
	ctx := context.Background()
	fm, store, _ := newDBBacked(t)
	folder, _ := fm.CreateFolder(ctx, files.Folder{Name: "Papers", Audience: "staff"})
	f, versions := fileWithVersions(t, fm, folder.ID, "scan.png", "one", "two", "three")

	if _, err := fm.DeleteFile(ctx, f.ID); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	if _, err := fm.GetFile(ctx, f.ID); !errors.Is(err, files.ErrFileNotFound) {
		t.Fatalf("GetFile after delete = %v, want ErrFileNotFound", err)
	}
	if _, err := fm.ListVersions(ctx, f.ID); !errors.Is(err, files.ErrFileNotFound) {
		t.Fatalf("ListVersions after delete = %v, want ErrFileNotFound", err)
	}
	if len(versions) != 3 {
		t.Fatalf("setup made %d versions, want 3", len(versions))
	}
	for _, v := range versions {
		if bytesAreHeld(store, v.StorageKey) {
			t.Errorf("version %d kept its bytes", v.Number)
		}
	}
}

func TestDeletingAFileLeavesAnotherFileUntouched(t *testing.T) {
	ctx := context.Background()
	fm, store, _ := newDBBacked(t)
	folder, _ := fm.CreateFolder(ctx, files.Folder{Name: "Papers", Audience: "staff"})
	gone, _ := fileWithVersions(t, fm, folder.ID, "gone.txt", "gone")
	kept, keptVersions := fileWithVersions(t, fm, folder.ID, "kept.txt", "kept one", "kept two")

	if _, err := fm.DeleteFile(ctx, gone.ID); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	got, err := fm.GetFile(ctx, kept.ID)
	if err != nil || got.CurrentVersion != 2 {
		t.Fatalf("the other file = %+v, %v", got, err)
	}
	vs, err := fm.ListVersions(ctx, kept.ID)
	if err != nil || len(vs) != 2 {
		t.Fatalf("the other file's versions = %d, %v", len(vs), err)
	}
	for i, v := range keptVersions {
		r, err := store.Get(ctx, v.StorageKey)
		if err != nil {
			t.Fatalf("the other file lost version %d's bytes: %v", v.Number, err)
		}
		body, _ := io.ReadAll(r)
		r.Close()
		want := []string{"kept two", "kept one"}[i]
		if string(body) != want {
			t.Errorf("version %d bytes = %q, want %q", v.Number, body, want)
		}
	}
}

func TestDeletingAFileThatIsNotThereIsRefusedByName(t *testing.T) {
	fm, _, _ := newDBBacked(t)
	if _, err := fm.DeleteFile(context.Background(), "no-such-file"); !errors.Is(err, files.ErrFileGone) {
		t.Fatalf("err = %v, want ErrFileGone", err)
	}
	if _, err := fm.DeleteFile(context.Background(), " "); !errors.Is(err, files.ErrInvalidFile) {
		t.Fatalf("a blank id = %v, want ErrInvalidFile", err)
	}
}

func TestDeletingTwiceAnswersAlreadyGone(t *testing.T) {
	ctx := context.Background()
	fm, _, _ := newDBBacked(t)
	folder, _ := fm.CreateFolder(ctx, files.Folder{Name: "Papers", Audience: "staff"})
	f, _ := fileWithVersions(t, fm, folder.ID, "a.txt", "a")
	if _, err := fm.DeleteFile(ctx, f.ID); err != nil {
		t.Fatalf("first DeleteFile: %v", err)
	}
	_, err := fm.DeleteFile(ctx, f.ID)
	if !errors.Is(err, files.ErrFileGone) || !strings.Contains(err.Error(), "already gone") {
		t.Fatalf("second DeleteFile = %v, want ErrFileGone saying already gone", err)
	}
}

func TestAFileWithNoVersionsCanBeDeleted(t *testing.T) {
	ctx := context.Background()
	fm, _, _ := newDBBacked(t)
	folder, _ := fm.CreateFolder(ctx, files.Folder{Name: "Papers", Audience: "staff"})
	f, _ := fm.CreateFile(ctx, files.File{FolderID: folder.ID, Name: "empty"})
	if _, err := fm.DeleteFile(ctx, f.ID); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	if _, err := fm.GetFile(ctx, f.ID); !errors.Is(err, files.ErrFileNotFound) {
		t.Fatalf("GetFile = %v", err)
	}
}

func TestAByteStoreFailureLeavesTheFileForARetry(t *testing.T) {
	ctx := context.Background()
	fm, flaky := newFlakyManager(t)
	folder, _ := fm.CreateFolder(ctx, files.Folder{Name: "Papers", Audience: "staff"})
	f, versions := fileWithVersions(t, fm, folder.ID, "a.txt", "one", "two")

	flaky.failDeletes = true
	if _, err := fm.DeleteFile(ctx, f.ID); err == nil {
		t.Fatal("DeleteFile hid a byte store failure")
	}
	if _, err := fm.GetFile(ctx, f.ID); err != nil {
		t.Fatalf("a failed delete removed the record: %v", err)
	}
	if vs, _ := fm.ListVersions(ctx, f.ID); len(vs) != 2 {
		t.Fatalf("a failed delete left %d versions, want 2", len(vs))
	}

	flaky.failDeletes = false
	if _, err := fm.DeleteFile(ctx, f.ID); err != nil {
		t.Fatalf("retry: %v", err)
	}
	for _, v := range versions {
		if bytesAreHeld(flaky, v.StorageKey) {
			t.Errorf("version %d kept its bytes after the retry", v.Number)
		}
	}
}
