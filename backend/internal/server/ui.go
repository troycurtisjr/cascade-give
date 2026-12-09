package server

import (
	_ "embed"
	"fmt"
	"net/http"
	"testing/fstest"

	specui "github.com/oaswrap/spec-ui"
	"github.com/oaswrap/spec-ui/config"
	"github.com/oaswrap/spec-ui/scalaremb"
)

//go:embed openapi.yaml
var embeddedOpenAPIYAML []byte

const (
	openAPIUIDocsPath   = "/ui"
	openAPIUIAssetsPath = "/ui/_assets"
	openAPIJSONPath     = "/openapi.json"
	openAPIYAMLPath     = "/openapi.yaml"
)

func (s *Server) mountOpenAPIUI() {
	specJSON, err := GetSpecJSON()
	if err != nil {
		panic(fmt.Sprintf("load embedded OpenAPI JSON spec: %v", err))
	}

	uiHandler := specui.NewHandler(
		specui.WithTitle("Cascade Give API"),
		specui.WithDocsPath(openAPIUIDocsPath),
		specui.WithAssetsPath(openAPIUIAssetsPath),
		specui.WithSpecPath(openAPIJSONPath),
		specui.WithCacheAge(0),
		specui.WithSpecIOFS("openapi.json", fstest.MapFS{
			"openapi.json": &fstest.MapFile{Data: specJSON},
		}),
		scalaremb.WithUI(config.Scalar{
			DarkMode: true,
		}),
	)

	s.router.Get(uiHandler.DocsPath(), uiHandler.DocsFunc())
	s.router.Get(openAPIUIDocsPath+"/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, openAPIUIDocsPath, http.StatusMovedPermanently)
	})
	if uiHandler.AssetsEnabled() {
		assetsHandler := uiHandler.Assets()
		s.router.Get(uiHandler.AssetsPath()+"/*", assetsHandler.ServeHTTP)
	}
	specHandler := uiHandler.Spec()
	s.router.Get(uiHandler.SpecPath(), specHandler.ServeHTTP)
	s.router.Get(openAPIYAMLPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(embeddedOpenAPIYAML)
	})
}
