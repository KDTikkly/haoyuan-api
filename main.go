package main

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"

	"portfolio/handlers"
)

func main() {
	// Ensure working directory is the directory containing the executable,
	// so relative paths like "data/projects.json" always resolve correctly.
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		// When running via "go run .", the exe is in a temp dir — skip that case
		if !strings.Contains(exeDir, "go-build") {
			if chErr := os.Chdir(exeDir); chErr != nil {
				log.Printf("warn: could not chdir to %s: %v", exeDir, chErr)
			}
		}
	}

	r := gin.Default()

	// ── CORS ──────────────────────────────────────────────────────────────────
	// 开发: ALLOWED_ORIGINS 未设置时默认允许 localhost
	// 生产: Railway 上设置 ALLOWED_ORIGINS=https://yourname.vercel.app,https://portfolio.yourdomain.com
	rawOrigins := os.Getenv("ALLOWED_ORIGINS")
	var allowOrigins []string
	if rawOrigins != "" {
		for _, o := range strings.Split(rawOrigins, ",") {
			if s := strings.TrimSpace(o); s != "" {
				allowOrigins = append(allowOrigins, s)
			}
		}
	} else {
		// 本地开发默认值
		allowOrigins = []string{
			"http://localhost:5173",
			"http://localhost:3000",
			"http://localhost:4173", // vite preview
			"https://haoyuanlin.uk",
			"https://www.haoyuanlin.uk",
		}
	}

	r.Use(cors.New(cors.Config{
		AllowOrigins:     allowOrigins,
		AllowMethods:     []string{"GET", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Accept"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: false,
		MaxAge:           12 * 3600,
	}))

	// ── Static assets (covers, media) ─────────────────────────────────────────
	r.Static("/assets", "./data/assets")

	// ── API routes ────────────────────────────────────────────────────────────
	api := r.Group("/api")
	{
		api.GET("/projects", handlers.GetProjects)
		api.GET("/projects/:id", handlers.GetProjectByID)
		api.GET("/projects/:id/content", handlers.GetProjectContent)
	}

	// ── Health check ──────────────────────────────────────────────────────────
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("Portfolio API running on :%s  (allowed origins: %v)", port, allowOrigins)
	if err := r.Run(":" + port); err != nil {
		log.Fatal(err)
	}
}
