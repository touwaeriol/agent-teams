package orchapi

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/touwaeriol/agent-teams/server/internal/browserhub"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/sshgw"
)

// registerBrowserNodes mounts the daemon's routes of the employees' browsers (docs/v2/browser.md §5):
// the first takes the node token, the others the session key it answers with.
func (a *API) registerBrowserNodes(r gin.IRoutes) {
	keyed := func(h func(*gin.Context, browserhub.Access)) gin.HandlerFunc { return a.withBrowserKey(h) }
	keys := gin.HandlerFunc(a.browserKeys)
	if a.e == nil {
		keys, keyed = offline, func(func(*gin.Context, browserhub.Access)) gin.HandlerFunc { return offline }
	}
	r.POST("/nodes/browser/keys", keys)
	r.GET("/nodes/browser/cdp", keyed(func(c *gin.Context, x browserhub.Access) { a.e.Browsers.ServeCDP(c.Writer, c.Request, x) }))
	r.GET("/nodes/browser/streams/:id", keyed(func(c *gin.Context, x browserhub.Access) {
		a.e.Browsers.ServeStream(c.Writer, c.Request, x, c.Param("id"))
	}))
	r.POST("/nodes/browser/files", keyed(a.uploadBrowserFile))
	r.GET("/nodes/browser/files/:guid", keyed(a.downloadBrowserFile))
}

func (a *API) browserKeys(c *gin.Context) {
	node, tokenHash, err := a.e.Gateway.AuthenticateHash(c.Request)
	if err != nil {
		nodegw.WriteAuthError(c.Writer, err)
		return
	}
	gen, err := strconv.Atoi(c.GetHeader(sshgw.HeaderOpenGen))
	session := c.GetHeader(sshgw.HeaderSession)
	if session == "" || err != nil {
		browserhub.Refuse(c.Writer, browserhub.ErrBadRequest)
		return
	}
	key, err := a.e.Browsers.IssueKey(c.Request.Context(), node.ID, tokenHash, session, gen)
	if err != nil {
		browserhub.Refuse(c.Writer, err)
		return
	}
	c.JSON(http.StatusOK, key)
}

// withBrowserKey runs h for a session key that is still good.
func (a *API) withBrowserKey(h func(*gin.Context, browserhub.Access)) gin.HandlerFunc {
	return func(c *gin.Context) {
		key, _ := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		x, err := a.e.Browsers.Open(c.Request.Context(), strings.TrimSpace(key))
		if err != nil {
			browserhub.Refuse(c.Writer, err)
			return
		}
		h(c, x)
	}
}

func (a *API) uploadBrowserFile(c *gin.Context, x browserhub.Access) {
	name := c.Query("name")
	if name == "" {
		browserhub.Refuse(c.Writer, browserhub.ErrBadRequest)
		return
	}
	body := http.MaxBytesReader(c.Writer, c.Request.Body, browsers.MaxFile)
	file, err := a.e.Browsers.Upload(c.Request.Context(), x, name, body)
	if err != nil {
		browserhub.Refuse(c.Writer, err)
		return
	}
	c.JSON(http.StatusOK, file)
}

func (a *API) downloadBrowserFile(c *gin.Context, x browserhub.Access) {
	f, taken, err := a.e.Browsers.Download(c.Request.Context(), x, c.Param("guid"))
	if err != nil {
		browserhub.Refuse(c.Writer, err)
		return
	}
	defer f.Close()
	c.Header("Content-Type", "application/octet-stream")
	c.Status(http.StatusOK)
	if _, err := io.Copy(c.Writer, f); err != nil {
		panic(http.ErrAbortHandler) // a normal end would pass a part off as the file
	}
	taken()
}
