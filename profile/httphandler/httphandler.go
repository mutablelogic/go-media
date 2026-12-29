package httphandler

import (
	_ "embed"
	"errors"
	"net/http"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	manager "github.com/mutablelogic/go-media/profile/manager"
	schema "github.com/mutablelogic/go-media/profile/schema"
	httprequest "github.com/mutablelogic/go-server/pkg/httprequest"
	httpresponse "github.com/mutablelogic/go-server/pkg/httpresponse"
	httprouter "github.com/mutablelogic/go-server/pkg/httprouter"
	jsonschema "github.com/mutablelogic/go-server/pkg/jsonschema"
	openapi "github.com/mutablelogic/go-server/pkg/openapi"
)

///////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

//go:embed README.md
var readme []byte

func RegisterCapabilityHandlers(manager *manager.Profile, router *httprouter.Router) error {
	// Parse the documentation
	documentation := openapi.ParseMarkdown(readme)

	// Add the documentation to the router
	router.Spec().AddTag("Capabilities", documentation.Section(2, "Container Formats").Body)

	return errors.Join(
		router.Register("containerformat", nil, func(path httprequest.PathItem) {
			path.Tag("Capabilities")

			// GET
			path.Get(func(w http.ResponseWriter, r *http.Request) {
				var req schema.FormatListRequest
				if err := httprequest.Query(r.URL.Query(), &req); err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
					return
				}

				response, err := manager.ListFormats(r.Context(), req)
				if err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
				} else {
					httpresponse.JSON(w, http.StatusOK, httprequest.Indent(r), response)
				}
			}, func(op httprequest.PathOperation) {
				op.Summary("List Container Formats")
				op.Description(documentation.Section(3, "GET /containerformat").Body)
				op.Query(jsonschema.MustFor[schema.FormatListRequest]())
				op.JSONResponse(http.StatusOK, jsonschema.MustFor[schema.FormatList](), "List of Formats")
			})
		}),
		router.Register("pixelformat", nil, func(path httprequest.PathItem) {
			path.Tag("Capabilities")

			// GET
			path.Get(func(w http.ResponseWriter, r *http.Request) {
				// Request
				var req schema.PixelFormatListRequest
				if err := httprequest.Query(r.URL.Query(), &req); err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
					return
				}

				// Response
				response, err := manager.ListPixelFormats(r.Context(), req)
				if err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
				} else {
					httpresponse.JSON(w, http.StatusOK, httprequest.Indent(r), response)
				}
			}, func(op httprequest.PathOperation) {
				op.Summary("List Pixel Formats")
				op.Description(documentation.Section(3, "GET /pixelformat").Body)
				op.Query(jsonschema.MustFor[schema.PixelFormatListRequest]())
				op.JSONResponse(http.StatusOK, jsonschema.MustFor[schema.PixelFormatList](), "List of Pixel Formats")
			})
		}),
		router.Register("sampleformat", nil, func(path httprequest.PathItem) {
			path.Tag("Capabilities")

			// GET
			path.Get(func(w http.ResponseWriter, r *http.Request) {
				// Request
				var req schema.SampleFormatListRequest
				if err := httprequest.Query(r.URL.Query(), &req); err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
					return
				}

				// Response
				response, err := manager.ListSampleFormats(r.Context(), req)
				if err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
				} else {
					httpresponse.JSON(w, http.StatusOK, httprequest.Indent(r), response)
				}
			}, func(op httprequest.PathOperation) {
				op.Summary("List Sample Formats")
				op.Description(documentation.Section(3, "GET /sampleformat").Body)
				op.Query(jsonschema.MustFor[schema.SampleFormatListRequest]())
				op.JSONResponse(http.StatusOK, jsonschema.MustFor[schema.SampleFormatList](), "List of Sample Formats")
			})
		}),
		router.Register("channellayout", nil, func(path httprequest.PathItem) {
			path.Tag("Capabilities")

			// GET
			path.Get(func(w http.ResponseWriter, r *http.Request) {
				// Request
				var req schema.ChannelLayoutListRequest
				if err := httprequest.Query(r.URL.Query(), &req); err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
					return
				}

				// Response
				response, err := manager.ListChannelLayouts(r.Context(), req)
				if err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
				} else {
					httpresponse.JSON(w, http.StatusOK, httprequest.Indent(r), response)
				}
			}, func(op httprequest.PathOperation) {
				op.Summary("List Channel Layouts")
				op.Description(documentation.Section(3, "GET /channellayout").Body)
				op.Query(jsonschema.MustFor[schema.ChannelLayoutListRequest]())
				op.JSONResponse(http.StatusOK, jsonschema.MustFor[schema.ChannelLayoutList](), "List of Channel Layouts")
			})
		}),
		router.Register("device", nil, func(path httprequest.PathItem) {
			path.Tag("Capabilities")

			// GET
			path.Get(func(w http.ResponseWriter, r *http.Request) {
				// Request
				var req schema.DeviceListRequest
				if err := httprequest.Query(r.URL.Query(), &req); err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
					return
				}

				// Response
				response, err := manager.ListDevices(r.Context(), req)
				if err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
				} else {
					httpresponse.JSON(w, http.StatusOK, httprequest.Indent(r), response)
				}
			}, func(op httprequest.PathOperation) {
				op.Summary("List Devices")
				op.Description(documentation.Section(3, "GET /device").Body)
				op.Query(jsonschema.MustFor[schema.DeviceListRequest]())
				op.JSONResponse(http.StatusOK, jsonschema.MustFor[schema.DeviceList](), "List of Devices")
			})
		}),
		router.Register("codec", nil, func(path httprequest.PathItem) {
			path.Tag("Capabilities")

			// GET
			path.Get(func(w http.ResponseWriter, r *http.Request) {
				var req schema.CodecListRequest
				if err := httprequest.Query(r.URL.Query(), &req); err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
					return
				}

				response, err := manager.ListCodecs(r.Context(), req)
				if err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
				} else {
					httpresponse.JSON(w, http.StatusOK, httprequest.Indent(r), response)
				}
			}, func(op httprequest.PathOperation) {
				op.Summary("List Codecs")
				op.Description(documentation.Section(3, "GET /codec").Body)
				op.Query(jsonschema.MustFor[schema.CodecListRequest]())
				op.JSONResponse(http.StatusOK, jsonschema.MustFor[schema.CodecList](), "List of Codecs")
			})
		}),
		router.Register("codec/{name}", nil, func(path httprequest.PathItem) {
			path.Tag("Capabilities")

			// GET
			path.Get(func(w http.ResponseWriter, r *http.Request) {
				var req schema.CodecGetRequest
				if err := httprequest.Query(r.URL.Query(), &req); err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
					return
				}

				response, err := manager.GetCodec(r.Context(), r.PathValue("name"), req)
				if err != nil {
					httpresponse.Error(w, gomedia.HTTPErr(err))
				} else {
					httpresponse.JSON(w, http.StatusOK, httprequest.Indent(r), response)
				}
			}, func(op httprequest.PathOperation) {
				op.Summary("Get Codec")
				op.Description(documentation.Section(3, "GET /codec/{name}").Body)
				op.Query(jsonschema.MustFor[schema.CodecGetRequest]())
				op.JSONResponse(http.StatusOK, jsonschema.MustFor[schema.Codec](), "Codec")
			})
		}),
	)
}
