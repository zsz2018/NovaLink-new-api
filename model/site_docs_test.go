package model

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSiteDocsPublicationAndDirectory(t *testing.T) {
	for _, engine := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			dsn := os.Getenv("TEST_" + strings.ToUpper(engine) + "_DSN")
			if engine == "sqlite" {
				dsn = "local"
				old := common.SQLitePath
				common.SQLitePath = filepath.Join(t.TempDir(), "docs.db")
				t.Cleanup(func() { common.SQLitePath = old })
			}
			if dsn == "" {
				t.Skip("isolated test database is not configured")
			}
			t.Setenv("SITE_DOC_TEST_DSN", dsn)
			db, dialect, err := chooseDB("SITE_DOC_TEST_DSN", false)
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
			require.False(t, db.Migrator().HasTable(&SiteDocDirectory{}), "use a disposable database without document tables")
			require.False(t, db.Migrator().HasTable(&SiteDocArticle{}), "use a disposable database without document tables")
			oldDB, oldDialect := DB, common.MainDatabaseType()
			DB = db
			common.SetMainDatabaseType(dialect)
			t.Cleanup(func() {
				DB = oldDB
				common.SetMainDatabaseType(oldDialect)
				assert.NoError(t, db.Migrator().DropTable(&SiteDocArticle{}, &SiteDocDirectory{}))
			})
			require.NoError(t, migrateSiteDocs(db))
			directory, err := GetSiteDocDirectory(false)
			require.NoError(t, err)
			require.Empty(t, directory.Groups)
			layout := SiteDocDirectoryEdit{Revision: directory.Revision, Groups: []SiteDocGroupOrder{{ID: "intro", Title: "入门"}, {ID: "api", Title: "API"}}}
			directory, err = SaveSiteDocDirectory(layout)
			require.NoError(t, err)
			layout.Revision = directory.Revision
			longBody := strings.Repeat("中文", 12000)
			edit := SiteDocArticleEdit{GroupID: "intro", Slug: "quick-start", Title: "快速开始", Body: longBody, Publish: true}
			published, err := SaveSiteDocArticle(0, edit)
			require.NoError(t, err)
			require.True(t, published.SlugLocked)
			_, err = SaveSiteDocArticle(0, edit)
			assert.ErrorIs(t, err, ErrDocSlugTaken)
			_, err = SaveSiteDocDirectory(layout)
			assert.ErrorIs(t, err, ErrDocDirectoryConflict, "creation invalidates an editor's directory revision")
			draft, err := SaveSiteDocArticle(0, SiteDocArticleEdit{GroupID: "api", Title: "未公开", Slug: "errors"})
			require.NoError(t, err)
			_, err = GetPublicSiteDocArticle(draft.Slug)
			assert.ErrorIs(t, err, ErrDocNotFound)
			public, err := GetSiteDocDirectory(true)
			require.NoError(t, err)
			assert.Equal(t, []SiteDocGroup{{ID: "intro", Title: "入门", Articles: []SiteDocEntry{{ID: published.ID, Title: edit.Title, Slug: edit.Slug}}}}, public.Groups)
			edit.Publish = false
			edit.Title = "接入指南"
			edit.Body = "新的正文"
			edit.Version = published.Version
			modified, err := SaveSiteDocArticle(published.ID, edit)
			require.NoError(t, err)
			assert.Equal(t, docModified, modified.Status)
			_, err = SaveSiteDocArticle(published.ID, edit)
			assert.ErrorIs(t, err, ErrDocConflict)
			edit.Version = modified.Version
			edit.Slug = "renamed"
			_, err = SaveSiteDocArticle(published.ID, edit)
			assert.ErrorIs(t, err, ErrDocSlugLocked)
			edit.Slug = published.Slug
			directory, err = GetSiteDocDirectory(false)
			require.NoError(t, err)
			layout.Revision = directory.Revision
			layout.Groups = []SiteDocGroupOrder{{ID: "api", Title: "API", ArticleIDs: []int{published.ID}}}
			_, err = SaveSiteDocDirectory(layout)
			assert.ErrorIs(t, err, ErrDocDirectoryInvalid, "hidden drafts must be retained when saving a directory")
			layout.Groups[0].ArticleIDs = append(layout.Groups[0].ArticleIDs, draft.ID)
			directory, err = SaveSiteDocDirectory(layout)
			require.NoError(t, err)
			assert.Equal(t, []SiteDocEntry{{ID: published.ID, Title: edit.Title, Slug: edit.Slug, Status: docModified}, {ID: draft.ID, Title: draft.Title, Slug: draft.Slug, Status: docDraft}}, directory.Groups[0].Articles)
			public, err = GetSiteDocDirectory(true)
			require.NoError(t, err)
			require.Len(t, public.Groups, 1)
			assert.Equal(t, "api", public.Groups[0].ID)
			assert.Equal(t, "快速开始", public.Groups[0].Articles[0].Title)
			live, err := GetPublicSiteDocArticle(edit.Slug)
			require.NoError(t, err)
			assert.Equal(t, longBody, live.Body)
			recorder := &migrationSQLRecorder{}
			require.NoError(t, migrateSiteDocs(db.Session(&gorm.Session{Logger: recorder})))
			assert.Empty(t, recorder.schemaMutations())
			afterMigration, err := GetSiteDocDirectory(false)
			require.NoError(t, err)
			assert.Equal(t, directory, afterMigration)
			duplicate := *published
			duplicate.ID = 0
			assert.Error(t, db.Create(&duplicate).Error, "slug index must remain unique after restart")
			admin, err := GetAdminSiteDocArticle(published.ID)
			require.NoError(t, err)
			assert.Equal(t, edit.Body, string(admin.Body))
			assert.True(t, admin.SlugLocked)
			unchanged, err := UnpublishSiteDocArticle(published.ID, modified.Version)
			require.NoError(t, err)
			assert.Equal(t, docUnpublished, unchanged.Status)
			_, err = GetPublicSiteDocArticle(edit.Slug)
			assert.ErrorIs(t, err, ErrDocNotFound)
			public, err = GetSiteDocDirectory(true)
			require.NoError(t, err)
			assert.Empty(t, public.Groups)
			edit.Version = unchanged.Version
			edit.Publish = true
			_, err = SaveSiteDocArticle(published.ID, edit)
			require.NoError(t, err)
			live, err = GetPublicSiteDocArticle(edit.Slug)
			require.NoError(t, err)
			assert.Equal(t, edit.Title, live.Title)
			assert.Equal(t, edit.Body, live.Body)
		})
	}
}
