package files_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	files "github.com/aosanya/mwanachama-backend-files"
)

func newDBBacked(t *testing.T) (files.FileManager, *files.DBStore, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}
	s, err := files.SpecFor("test")
	if err != nil {
		t.Fatalf("SpecFor: %v", err)
	}
	if err := files.Provision(db, s); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	store, err := files.NewDBStore(db, s)
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	fm, err := files.NewFileManager(db, s, store)
	if err != nil {
		t.Fatalf("NewFileManager: %v", err)
	}
	return fm, store, db
}

func storedContent(t *testing.T, store files.ByteStore, key string) []byte {
	t.Helper()
	r, err := store.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	defer r.Close()
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read %q: %v", key, err)
	}
	return got
}

func TestTheDatabaseStorePutsGetsAndDeletesBytes(t *testing.T) {
	ctx := context.Background()
	_, store, _ := newDBBacked(t)
	if err := store.Put(ctx, "k1", strings.NewReader("hello")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := storedContent(t, store, "k1"); string(got) != "hello" {
		t.Fatalf("Get = %q, want hello", got)
	}
	if err := store.Put(ctx, "k1", strings.NewReader("replaced")); err != nil {
		t.Fatalf("Put again: %v", err)
	}
	if got := storedContent(t, store, "k1"); string(got) != "replaced" {
		t.Fatalf("Get after second Put = %q, want replaced", got)
	}
	if err := store.Delete(ctx, "k1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Get(ctx, "k1"); !errors.Is(err, files.ErrBytesNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrBytesNotFound", err)
	}
	if err := store.Delete(ctx, "k1"); err != nil {
		t.Fatalf("Delete of bytes already gone = %v, want nil", err)
	}
}

func TestTheDatabaseStoreKeepsEveryByteValue(t *testing.T) {
	ctx := context.Background()
	_, store, _ := newDBBacked(t)
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	if err := store.Put(ctx, "all", bytes.NewReader(all)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := storedContent(t, store, "all"); !bytes.Equal(got, all) {
		t.Fatalf("Get returned different bytes than were put")
	}
	if err := store.Put(ctx, "empty", bytes.NewReader(nil)); err != nil {
		t.Fatalf("Put empty: %v", err)
	}
	if got := storedContent(t, store, "empty"); len(got) != 0 {
		t.Fatalf("Get empty = %d bytes", len(got))
	}
}

func TestTheDatabaseStoreRefusesBytesOverFiveMegabytes(t *testing.T) {
	ctx := context.Background()
	_, store, _ := newDBBacked(t)
	atLimit := bytes.Repeat([]byte{7}, files.MaxStoredBytes)
	if err := store.Put(ctx, "at-limit", bytes.NewReader(atLimit)); err != nil {
		t.Fatalf("Put of exactly the limit: %v", err)
	}
	over := bytes.Repeat([]byte{7}, files.MaxStoredBytes+1)
	if err := store.Put(ctx, "over", bytes.NewReader(over)); !errors.Is(err, files.ErrBytesTooLarge) {
		t.Fatalf("Put one byte over the limit = %v, want ErrBytesTooLarge", err)
	}
	if _, err := store.Get(ctx, "over"); !errors.Is(err, files.ErrBytesNotFound) {
		t.Fatalf("a refused Put left bytes behind: %v", err)
	}
}

func TestTheDatabaseStoreLimitIsFiveMegabytes(t *testing.T) {
	if files.MaxStoredBytes != 5*1024*1024 {
		t.Fatalf("MaxStoredBytes = %d, want 5 MiB", files.MaxStoredBytes)
	}
}

func TestTheDatabaseStoreRefusesAKeyThatIsNotAStorageKey(t *testing.T) {
	_, store, _ := newDBBacked(t)
	for _, key := range []string{"../escape", "a/b", "", ".hidden"} {
		if err := store.Put(context.Background(), key, strings.NewReader("x")); !errors.Is(err, files.ErrInvalidKey) {
			t.Errorf("Put(%q) = %v, want ErrInvalidKey", key, err)
		}
	}
}

func TestTheDatabaseStoreNeedsItsObjectDeclared(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if _, err := files.NewDBStore(db, nil); err == nil {
		t.Fatal("NewDBStore accepted a nil spec")
	}
	if _, err := files.NewDBStore(nil, nil); err == nil {
		t.Fatal("NewDBStore accepted a nil database")
	}
}

func TestVersionBytesLiveInTheirOwnTableAndNeverInARecordOrAList(t *testing.T) {
	ctx := context.Background()
	fm, store, db := newDBBacked(t)
	folder, _ := fm.CreateFolder(ctx, files.Folder{Name: "Papers", Audience: "staff"})
	f, _ := fm.CreateFile(ctx, files.File{FolderID: folder.ID, Name: "note.txt"})
	secret := "the-bytes-of-the-file"
	v, err := fm.AddVersion(ctx, files.Version{FileID: f.ID, Content: []byte(secret), UploadedBy: "actor-1"})
	if err != nil {
		t.Fatalf("AddVersion: %v", err)
	}

	read, _ := fm.GetFile(ctx, f.ID)
	listed, _ := fm.ListVersions(ctx, f.ID)
	for name, v := range map[string]any{"file": read, "version list": listed, "new version": v} {
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "Y29udGVudA") {
			t.Errorf("the %s carries the bytes: %s", name, raw)
		}
	}

	tables, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatalf("GetTables: %v", err)
	}
	var holders []string
	for _, table := range tables {
		if strings.HasSuffix(table, "_test") {
			continue
		}
		cols, err := db.Migrator().ColumnTypes(table)
		if err != nil {
			t.Fatalf("ColumnTypes(%s): %v", table, err)
		}
		for _, c := range cols {
			if strings.EqualFold(c.DatabaseTypeName(), "blob") {
				holders = append(holders, table)
			}
		}
	}
	if len(holders) != 1 {
		t.Fatalf("tables with a bytes column = %v, want exactly one", holders)
	}
	var count int64
	if err := db.Table(holders[0]).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("rows in %s = %d, %v; want 1", holders[0], count, err)
	}
	stored, _ := store.Get(ctx, listed[0].StorageKey)
	defer stored.Close()
	got, _ := io.ReadAll(stored)
	if string(got) != secret {
		t.Fatalf("stored bytes = %q", got)
	}
}
