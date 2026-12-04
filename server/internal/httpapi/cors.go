package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

const (
	corsAllowHeaders  = "Authorization, Content-Type, X-Request-Id, Idempotency-Key, If-None-Match, X-Client-Auth"
	corsExposeHeaders = "ETag, X-Layout-Id, X-Session-Token, X-Media-Ticket"
	corsAllowMethods  = "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS"
)

// cors lets bundled client shells (desktop app://, mobile capacitor://localhost and https://localhost)
// call the API with Authorization: Bearer. Ambient credentials (cookies) are never allowed cross-origin.
func cors(c *gin.Context) {
	if c.GetHeader("Origin") == "" {
		c.Next()
		return
	}
	h := c.Writer.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", corsExposeHeaders)
	if c.Request.Method == http.MethodOptions && c.GetHeader("Access-Control-Request-Method") != "" {
		h.Set("Access-Control-Allow-Methods", corsAllowMethods)
		h.Set("Access-Control-Allow-Headers", corsAllowHeaders)
		h.Set("Access-Control-Max-Age", "86400")
		c.Status(http.StatusNoContent)
		c.Writer.WriteHeaderNow()
		c.Abort()
		return
	}
	c.Next()
}
