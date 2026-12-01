package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func siteDocResponse(c *gin.Context, data any, err error) {
	if err == nil {
		common.ApiSuccess(c, data)
		return
	}
	status := http.StatusBadRequest
	switch err {
	case model.ErrDocNotFound:
		status = http.StatusNotFound
	case model.ErrDocSlugTaken, model.ErrDocConflict, model.ErrDocDirectoryConflict:
		status = http.StatusConflict
	case model.ErrDocInvalid, model.ErrDocDirectoryInvalid, model.ErrDocSlugLocked:
	default:
		status = http.StatusInternalServerError
		err = common.NewMessage("Failed to load or save site documents")
	}
	common.ApiErrorStatus(c, status, err)
}

func siteDocArticleID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		siteDocResponse(c, nil, model.ErrDocNotFound)
		return 0, false
	}
	return id, true
}

func GetSiteDocs(c *gin.Context) {
	catalog, err := model.GetSiteDocDirectory(true)
	siteDocResponse(c, catalog, err)
}

func GetSiteDoc(c *gin.Context) {
	article, err := model.GetPublicSiteDocArticle(c.Param("slug"))
	siteDocResponse(c, article, err)
}

func GetAdminSiteDocDirectory(c *gin.Context) {
	catalog, err := model.GetSiteDocDirectory(false)
	siteDocResponse(c, catalog, err)
}

func SaveAdminSiteDocDirectory(c *gin.Context) {
	var edit model.SiteDocDirectoryEdit
	if err := common.DecodeJsonBodyStrict(http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20), &edit); err != nil {
		siteDocResponse(c, nil, model.ErrDocDirectoryInvalid)
		return
	}
	catalog, err := model.SaveSiteDocDirectory(edit)
	siteDocResponse(c, catalog, err)
}

func GetAdminSiteDoc(c *gin.Context) {
	id, ok := siteDocArticleID(c)
	if !ok {
		return
	}
	article, err := model.GetAdminSiteDocArticle(id)
	siteDocResponse(c, article, err)
}

func SaveAdminSiteDoc(c *gin.Context) {
	var id int
	if c.Request.Method == http.MethodPut {
		var ok bool
		id, ok = siteDocArticleID(c)
		if !ok {
			return
		}
	}
	var edit model.SiteDocArticleEdit
	// A 1 MiB document can use six bytes per character in JSON escapes.
	if err := common.DecodeJsonBodyStrict(http.MaxBytesReader(c.Writer, c.Request.Body, 7<<20), &edit); err != nil {
		siteDocResponse(c, nil, model.ErrDocInvalid)
		return
	}
	article, err := model.SaveSiteDocArticle(id, edit)
	siteDocResponse(c, article, err)
}

func UnpublishAdminSiteDoc(c *gin.Context) {
	id, ok := siteDocArticleID(c)
	if !ok {
		return
	}
	var edit struct {
		Version int64 `json:"version"`
	}
	if err := common.DecodeJsonBodyStrict(http.MaxBytesReader(c.Writer, c.Request.Body, 1024), &edit); err != nil {
		siteDocResponse(c, nil, model.ErrDocInvalid)
		return
	}
	article, err := model.UnpublishSiteDocArticle(id, edit.Version)
	siteDocResponse(c, article, err)
}
