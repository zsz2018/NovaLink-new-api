package model

import (
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrDocNotFound          = common.NewMessage("Document unavailable")
	ErrDocSlugTaken         = common.NewMessage("This document address is already in use")
	ErrDocSlugLocked        = common.NewMessage("This document address is locked after publication")
	ErrDocConflict          = common.NewMessage("This document has changed. Reload it before saving")
	ErrDocDirectoryConflict = common.NewMessage("The document directory has changed. Reload it before saving")
	ErrDocInvalid           = common.NewMessage("Invalid document title, address or content")
	ErrDocDirectoryInvalid  = common.NewMessage("Invalid document directory")
	docSlugPattern          = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	docGroupIDPattern       = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
)

const (
	docDraft       = "draft"
	docPublished   = "published"
	docModified    = "modified"
	docUnpublished = "unpublished"
)

// The directory holds ordered group metadata and article IDs. Article bodies
// have their own rows and optimistic versions, independent of directory edits.
type SiteDocDirectory struct {
	ID       int      `gorm:"primaryKey;autoIncrement:false"`
	Revision int64    `gorm:"not null"`
	Contents LongText `gorm:"not null"`
}

type SiteDocArticle struct {
	ID             int      `json:"id" gorm:"primaryKey"`
	Slug           string   `json:"slug" gorm:"size:96;uniqueIndex;not null"`
	Title          string   `json:"title" gorm:"size:200;not null"`
	Body           LongText `json:"body" gorm:"not null"`
	Status         string   `json:"status" gorm:"size:16;not null"`
	Version        int64    `json:"version" gorm:"not null"`
	PublishedTitle string   `json:"-" gorm:"size:200;not null"`
	PublishedBody  LongText `json:"-" gorm:"not null"`
	SlugLocked     bool     `json:"slug_locked" gorm:"-"`
}

type SiteDocPublicArticle struct {
	ID    int    `json:"id"`
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

type SiteDocGroupOrder struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	ArticleIDs []int  `json:"article_ids"`
}

type SiteDocDirectoryEdit struct {
	Revision int64               `json:"revision"`
	Groups   []SiteDocGroupOrder `json:"groups"`
}

type SiteDocEntry struct {
	ID     int    `json:"id"`
	Slug   string `json:"slug"`
	Title  string `json:"title"`
	Status string `json:"status,omitempty"`
}

type SiteDocGroup struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Articles []SiteDocEntry `json:"articles"`
}

type SiteDocCatalog struct {
	Revision int64          `json:"revision,omitempty"`
	Groups   []SiteDocGroup `json:"groups"`
}

type SiteDocArticleEdit struct {
	GroupID string `json:"group_id"`
	Version int64  `json:"version"`
	Title   string `json:"title"`
	Slug    string `json:"slug"`
	Body    string `json:"body"`
	Publish bool   `json:"publish"`
}

func migrateSiteDocs(db *gorm.DB) error {
	if err := db.AutoMigrate(&SiteDocDirectory{}, &SiteDocArticle{}); err != nil {
		return err
	}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&SiteDocDirectory{ID: 1, Revision: 1, Contents: "[]"}).Error
}

// Serialize infrequent administrator writes. Start with a write on SQLite,
// where a deferred read transaction cannot safely be upgraded to a writer.
func lockSiteDocDirectory(tx *gorm.DB) (*SiteDocDirectory, error) {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		if err := tx.Model(&SiteDocDirectory{}).Where("id = ?", 1).UpdateColumn("revision", gorm.Expr("revision")).Error; err != nil {
			return nil, err
		}
	}
	var dir SiteDocDirectory
	return &dir, lockForUpdate(tx).First(&dir, 1).Error
}

func (dir *SiteDocDirectory) storeOrder(tx *gorm.DB, groups []SiteDocGroupOrder) error {
	serialized, err := common.Marshal(groups)
	if err != nil {
		return err
	}
	dir.Contents = LongText(serialized)
	dir.Revision++
	return tx.Save(dir).Error
}

func (dir *SiteDocDirectory) catalog(tx *gorm.DB, public bool) (*SiteDocCatalog, error) {
	var order []SiteDocGroupOrder
	if err := common.UnmarshalJsonStr(string(dir.Contents), &order); err != nil {
		return nil, err
	}
	q := tx.Model(&SiteDocArticle{})
	if public {
		q = q.Where("status IN ?", []string{docPublished, docModified}).Select("id, slug, published_title AS title")
	} else {
		q = q.Select("id, slug, title, status")
	}
	var entries []SiteDocEntry
	if err := q.Find(&entries).Error; err != nil {
		return nil, err
	}
	byID := make(map[int]SiteDocEntry, len(entries))
	for _, entry := range entries {
		byID[entry.ID] = entry
	}
	catalog := SiteDocCatalog{Groups: make([]SiteDocGroup, 0, len(order))}
	if !public {
		catalog.Revision = dir.Revision
	}
	for _, group := range order {
		view := SiteDocGroup{ID: group.ID, Title: group.Title, Articles: []SiteDocEntry{}}
		for _, id := range group.ArticleIDs {
			if entry, ok := byID[id]; ok {
				view.Articles = append(view.Articles, entry)
			}
		}
		if !public || len(view.Articles) > 0 {
			catalog.Groups = append(catalog.Groups, view)
		}
	}
	return &catalog, nil
}

func GetSiteDocDirectory(public bool) (*SiteDocCatalog, error) {
	var catalog *SiteDocCatalog
	err := DB.Transaction(func(tx *gorm.DB) error {
		var dir SiteDocDirectory
		if err := tx.First(&dir, 1).Error; err != nil {
			return err
		}
		var err error
		catalog, err = dir.catalog(tx, public)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return catalog, err
}

func SaveSiteDocDirectory(edit SiteDocDirectoryEdit) (*SiteDocCatalog, error) {
	if edit.Groups == nil || len(edit.Groups) > 512 {
		return nil, ErrDocDirectoryInvalid
	}
	groups := make(map[string]bool, len(edit.Groups))
	assigned := make(map[int]bool)
	for i := range edit.Groups {
		g := &edit.Groups[i]
		g.Title = strings.TrimSpace(g.Title)
		if !docGroupIDPattern.MatchString(g.ID) || groups[g.ID] || !validSiteDocTitle(g.Title) {
			return nil, ErrDocDirectoryInvalid
		}
		groups[g.ID] = true
		for _, id := range g.ArticleIDs {
			if id < 1 || assigned[id] {
				return nil, ErrDocDirectoryInvalid
			}
			assigned[id] = true
		}
	}
	var catalog *SiteDocCatalog
	err := DB.Transaction(func(tx *gorm.DB) error {
		dir, err := lockSiteDocDirectory(tx)
		if err != nil {
			return err
		}
		if edit.Revision != dir.Revision {
			return ErrDocDirectoryConflict
		}
		var ids []int
		if err := tx.Model(&SiteDocArticle{}).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) != len(assigned) {
			return ErrDocDirectoryInvalid
		}
		for _, id := range ids {
			if !assigned[id] {
				return ErrDocDirectoryInvalid
			}
		}
		if err := dir.storeOrder(tx, edit.Groups); err != nil {
			return err
		}
		catalog, err = dir.catalog(tx, false)
		return err
	})
	return catalog, err
}

func validSiteDocTitle(title string) bool {
	return title != "" && utf8.RuneCountInString(title) <= 200 && !strings.ContainsRune(title, 0)
}

func GetPublicSiteDocArticle(slug string) (*SiteDocPublicArticle, error) {
	if len(slug) > 96 || !docSlugPattern.MatchString(slug) {
		return nil, ErrDocNotFound
	}
	var article SiteDocPublicArticle
	err := DB.Model(&SiteDocArticle{}).Select("id, slug, published_title AS title, published_body AS body").Where("slug = ? AND status IN ?", slug, []string{docPublished, docModified}).Take(&article).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrDocNotFound
	}
	return &article, err
}

func getAdminSiteDocArticle(tx *gorm.DB, id int) (*SiteDocArticle, error) {
	var article SiteDocArticle
	err := tx.First(&article, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrDocNotFound
	}
	article.SlugLocked = article.Status != docDraft
	return &article, err
}

func GetAdminSiteDocArticle(id int) (*SiteDocArticle, error) { return getAdminSiteDocArticle(DB, id) }

func SaveSiteDocArticle(id int, edit SiteDocArticleEdit) (*SiteDocArticle, error) {
	edit.Title = strings.TrimSpace(edit.Title)
	if !validSiteDocTitle(edit.Title) || len(edit.Slug) > 96 || !docSlugPattern.MatchString(edit.Slug) || len(edit.Body) > 1<<20 || strings.ContainsRune(edit.Body, 0) || (edit.Publish && strings.TrimSpace(edit.Body) == "") {
		return nil, ErrDocInvalid
	}
	var result *SiteDocArticle
	err := DB.Transaction(func(tx *gorm.DB) error {
		dir, err := lockSiteDocDirectory(tx)
		if err != nil {
			return err
		}
		article := &SiteDocArticle{Status: docDraft}
		if id > 0 {
			article, err = getAdminSiteDocArticle(tx, id)
			if err != nil {
				return err
			}
			if article.Version != edit.Version {
				return ErrDocConflict
			}
			if article.SlugLocked && article.Slug != edit.Slug {
				return ErrDocSlugLocked
			}
		}
		if article.Slug != edit.Slug {
			var taken int64
			if err := tx.Model(&SiteDocArticle{}).Where("slug = ?", edit.Slug).Count(&taken).Error; err != nil {
				return err
			}
			if taken > 0 {
				return ErrDocSlugTaken
			}
		}
		article.Version++
		article.Title, article.Slug, article.Body = edit.Title, edit.Slug, LongText(edit.Body)
		if edit.Publish {
			article.Status = docPublished
			article.PublishedBody, article.PublishedTitle = article.Body, article.Title
		} else if article.Status == docPublished || article.Status == docModified {
			article.Status = docPublished
			if article.Title != article.PublishedTitle || article.Body != article.PublishedBody {
				article.Status = docModified
			}
		}
		article.SlugLocked = article.Status != docDraft
		if err := tx.Save(article).Error; err != nil {
			return err
		}
		if id == 0 {
			var groups []SiteDocGroupOrder
			if err := common.UnmarshalJsonStr(string(dir.Contents), &groups); err != nil {
				return err
			}
			i := slices.IndexFunc(groups, func(g SiteDocGroupOrder) bool { return g.ID == edit.GroupID })
			if i < 0 {
				return ErrDocDirectoryInvalid
			}
			groups[i].ArticleIDs = append(groups[i].ArticleIDs, article.ID)
			if err := dir.storeOrder(tx, groups); err != nil {
				return err
			}
		}
		result = article
		return nil
	})
	return result, err
}

func UnpublishSiteDocArticle(id int, version int64) (*SiteDocArticle, error) {
	var result *SiteDocArticle
	err := DB.Transaction(func(tx *gorm.DB) error {
		if _, err := lockSiteDocDirectory(tx); err != nil {
			return err
		}
		article, err := getAdminSiteDocArticle(tx, id)
		if err != nil {
			return err
		}
		if article.Version != version {
			return ErrDocConflict
		}
		if article.Status != docModified && article.Status != docPublished {
			return ErrDocInvalid
		}
		article.Status = docUnpublished
		article.Version++
		if err := tx.Model(article).Select("Status", "Version").Updates(article).Error; err != nil {
			return err
		}
		result = article
		return nil
	})
	return result, err
}
