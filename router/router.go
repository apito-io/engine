package router

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/apito-io/engine/controller"
	"github.com/apito-io/engine/database"
	"github.com/apito-io/engine/telemetry"

	//"github.com/apito-io/engine/controller/middleware"
	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/resolver"
	im "github.com/apito-io/engine/router/middleware"
	"github.com/apito-io/engine/utility"
	"github.com/jboursiquot/go-proverbs"
	"github.com/labstack/echo-contrib/pprof"
	"github.com/labstack/echo/v4"
)

// InitRouter #todo manage better connection in redis and gRPC
// connection pool for grpc tried but no use !!

func InitRouter(cfg *models.Config) (*echo.Echo, error) {

	fmt.Println("initializing apito engine router")
	router := echo.New()
	pprof.Register(router)

	// Populated after GraphQLServer + ConnectionManager init (see below).
	var connectionManagerRef *database.ConnectionManager
	router.Use(im.RecoverWithConnectionEvict(&connectionManagerRef))

	//router.Use(middleware.Logger())
	/*router.Use(middleware.LoggerWithConfig(middleware.LoggerConfig{
		Format: "[${time_rfc3339}] ${status} ${method} ${path} (${remote_ip}) ${latency_human}\n",
		Output: router.Logger.Output(),
	}))*/
	router.Use(im.CORSMiddleware(cfg))

	// Once it's done, you can attach the handler as one of your middleware
	//router.Use(sentryecho.New(sentryecho.Options{}))

	router.GET("/", func(c echo.Context) error {
		return c.JSON(http.StatusOK, &models.HttpResponse{
			Message: proverbs.Random().Saying,
			Code:    http.StatusOK,
		})
	})

	router.GET("/heartbeat", func(i echo.Context) error {
		return i.JSON(http.StatusOK, &models.HttpResponse{
			Message: "Beating",
			Code:    http.StatusOK,
		})
	})

	healthOK := func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]string{"status": "ok"})
	}
	router.GET("/health", healthOK)
	router.GET("/healthz", healthOK)

	// for google cloud run ssl
	router.GET("/.well-known/acme-challenge/:token", func(c echo.Context) error {
		return c.String(http.StatusOK, c.Param("token"))
	})

	//router.Use(middleware.Static("files/storage"))
	router.Static("/static/media", "files/storage")

	/*
		cacheDriver, err := badger.GetBadgerDriver(cfg)
		if err != nil {
			panic(err.Error())
		}
	*/

	// init the system driver first
	//systemDriver, err := firestore.GetFirestoreDriver(cfg)

	/*systemQueueDriver, err := redis.GetRedisDriver(cfg)
	if err != nil {
		panic(err.Error())
	}*/

	extensionRoute := router.Group("plugin")

	fmt.Println("building graphql server instance")
	ctx := context.Background()
	server, err := resolver.BuildGraphQLWithFactory(ctx, cfg, extensionRoute, router)
	if err != nil {
		fmt.Println(err.Error())
		return nil, err
	}

	/*fmt.Println("building system graphql queries and mutations")
	server.BuildServerQueriesAndMutations()*/

	fmt.Println(" ---> loading local plugins <--- ")
	host, err := database.ResolvePluginHost(cfg)
	if err != nil {
		return nil, err
	}
	concreteServer := server.GetConcreteServer().(*resolver.GraphQLServer)
	if err = host.Load(ctx, concreteServer); err != nil {
		fmt.Printf("Error loading plugins: %v\n", err)
	}

	fmt.Println(" ---> waiting for plugins to finish loading <--- ")
	server.WaitForPluginsToLoad()
	server.PrintAllPluginRoutes()

	fmt.Println(" ---> initializing plugin health monitor <--- ")
	host.StartMonitoring(ctx, concreteServer)

	fmt.Println(" ---> initializing connection pool monitor <--- ")
	// Create and start connection pool monitoring
	connectionManager := concreteServer.GetConnectionManager()
	if connectionManager != nil {
		connectionManagerRef = connectionManager
		telemetry.RegisterConnectionManagerObservers(cfg, connectionManager)
		connectionMonitor := database.NewConnectionMonitor(connectionManager)
		go func() {
			connectionMonitor.StartMonitoring(ctx)
		}()
		concreteServer.SetConnectionMonitor(connectionMonitor)
	} else {
		fmt.Println("⚠️ [CONNECTION-MONITOR] Connection manager not available, skipping monitor setup")
	}

	fmt.Println(" ---> initializing goroutine monitor <--- ")
	// Create and start goroutine monitoring
	goroutineMonitor := utility.NewGoroutineMonitor()
	go func() {
		goroutineMonitor.StartMonitoring(ctx)
	}()

	fmt.Println("initializing graphql & auth controller")
	graphCtrl := controller.GetGraphQLController(cfg, server.GetConcreteServer().(*resolver.GraphQLServer))
	authCtrl := controller.GetAuthController(cfg, server.GetConcreteServer().(*resolver.GraphQLServer))
	pluginV2Ctrl := controller.NewPluginV2Controller(server.GetConcreteServer().(*resolver.GraphQLServer))

	/*authv3Routes := router.Group("auth/v3")
	{
		authv3Routes.POST("/login", authCtrl.LoginV3)
		authv3Routes.POST("/register", authCtrl.RegisterV3)
		//authv3Routes.GET("/logout", authCtrl.LogoutV3)
		//authv3Routes.POST("/verify/email", authCtrl.VerifyV3)
	}*/

	authV2Routes := router.Group("auth/v2")
	{
		authV2Routes.POST("/login", authCtrl.LoginV2)
		authV2Routes.POST("/register", authCtrl.RegisterV2)
		//authV2Routes.POST("/logout", authCtrl.LogoutV2)
		authV2Routes.POST("/verify/email", authCtrl.VerifyV2)
		authV2Routes.POST("/forget/password/request", authCtrl.ForgetPasswordRequestV2)
		authV2Routes.POST("/forget/password/verify", authCtrl.ForgetPasswordConfirmedV2)

		//authV2Routes.POST("/verify/email/resend", authCtrl.ResendVerificationEmailV2)
	}

	authV2ProtectedRoutes := router.Group("auth/v2")
	authV2ProtectedRoutes.Use(server.Authorize())
	{
		authV2ProtectedRoutes.POST("/logout", authCtrl.LogoutV2)

		authV2ProtectedRoutes.POST("/change/password", authCtrl.ChangePasswordV2)
	}

	// Admin routes (protected by APITO_ADMIN_RESET_SECRET in request body)
	adminAPI := router.Group("/admin")
	adminAPI.POST("/reset-password", authCtrl.AdminResetPasswordV2)

	// BFF identity verification is a dedicated app-user endpoint. It does not
	// trust x-apito-user-id, x-apito-tenant-id, role, or business headers.
	router.GET("/secured/auth/identity", authCtrl.GetProjectUserIdentity)

	router.POST("/system/cli/v1/login/start", authCtrl.CLILoginStart)
	router.POST("/system/cli/v1/login/poll", authCtrl.CLILoginPoll)
	router.GET("/system/cli/v1/login/verify", authCtrl.CLILoginVerify)
	router.POST("/system/mcp/v1/login/start", authCtrl.MCPLoginStart)
	router.POST("/system/mcp/v1/login/poll", authCtrl.MCPLoginPoll)
	router.GET("/system/mcp/v1/login/verify", authCtrl.MCPLoginVerify)

	/*authv3ProtectedRoutes := router.Group("auth/v3")
	authv3ProtectedRoutes.Use(server.Authorize())
	{
		authv3ProtectedRoutes.POST("/switch", authCtrl.ProjectSwitchV3)
		authv3ProtectedRoutes.POST("/logout", authCtrl.LogoutV3)
	}*/

	systemRoutes := router.Group("/system")
	systemRoutes.Use(server.Authorize())
	{

		syncRoutes := systemRoutes.Group("/sync")
		{
			syncRoutes.GET("/token/list", authCtrl.ListSyncTokens)
			syncRoutes.POST("/token/create", authCtrl.GenerateSyncToken)
			syncRoutes.POST("/token/delete", authCtrl.DeleteSyncToken)
			syncRoutes.POST("/project", authCtrl.SyncProject)
		}

		accessTokenRoutes := systemRoutes.Group("/access-tokens")
		{
			accessTokenRoutes.GET("/me", authCtrl.GetAccessTokenMe)
			accessTokenRoutes.GET("", authCtrl.ListAccessTokens)
			accessTokenRoutes.POST("", authCtrl.CreateAccessToken)
			accessTokenRoutes.POST("/revoke", authCtrl.RevokeAccessToken)
			accessTokenRoutes.POST("/rotate", authCtrl.RotateAccessToken)
			accessTokenRoutes.GET("/catalog", authCtrl.ListAccessTokenCatalog)
			accessTokenRoutes.GET("/administrable-projects", authCtrl.ListAdministrableProjects)
		}

		systemUser := systemRoutes.Group("/user")
		{
			systemUser.GET("/profile", authCtrl.GetProfile)
			systemUser.POST("/profile", authCtrl.UpdateProfile)
		}

		projectRoutes := systemRoutes.Group("/project")
		{
			projectRoutes.POST("/switch", authCtrl.ProjectSwitchV2)
			projectRoutes.GET("/schema-draft", func(c echo.Context) error {
				return resolver.HandleLocalSchemaDraft(c, server)
			})
			projectRoutes.POST("/schema-draft/publish", func(c echo.Context) error {
				return resolver.HandleLocalSchemaDraft(c, server)
			})
			projectRoutes.DELETE("/schema-draft", func(c echo.Context) error {
				return resolver.HandleLocalSchemaDraft(c, server)
			})
			projectRoutes.POST("/sql-query", func(c echo.Context) error {
				return resolver.HandleProjectSQLQuery(c, server)
			})
			projectRoutes.POST("/create", authCtrl.ProjectCreation)
			projectRoutes.POST("/demo/switch", authCtrl.DemoProjectSwitch)
			projectRoutes.POST("/name/check", authCtrl.ProjectNameCheck)
			projectRoutes.POST("/list", authCtrl.ProjectList)
			projectRoutes.POST("/delete", authCtrl.ProjectDelete)
		}

		databaseRoutes := systemRoutes.Group("/database")
		{
			dbCheck := authCtrl.DatabaseCheck
			if cfg.DatabaseCheckWrapper != nil {
				if wrap, ok := cfg.DatabaseCheckWrapper.(func(any) echo.HandlerFunc); ok {
					dbCheck = wrap(authCtrl)
				}
			}
			databaseRoutes.POST("/check", dbCheck)
		}

		systemRoutes.GET("/cache/list", graphCtrl.GetSystemCacheInfo)

		systemRoutes.GET("/doc/:id", graphCtrl.RESTApiDocGenerator)

		systemRoutes.POST("/graphql", graphCtrl.SystemGraphQL)
		systemRoutes.Any("/graphql/subscription", graphCtrl.SubscriptionWrapHandler)

		// Legacy plugin upload (keeping for backwards compatibility)
		//systemRoutes.POST("/plugin/upload", graphCtrl.PluginUpload) deprecated

		systemRoutes.GET("/health", graphCtrl.SystemHealth)
		systemRoutes.GET("/cli/v1/capabilities", authCtrl.CLICapabilities)
		systemRoutes.POST("/cli/v1/login/approve", authCtrl.CLILoginApprove)
		systemRoutes.POST("/mcp/v1/login/approve", authCtrl.MCPLoginApprove)

		// Plugin management routes with cloud sync authentication
		//pluginRoutes := systemRoutes.Group("/plugin", middleware.CloudSyncKeyAuth())
		pluginRoutes := systemRoutes.Group("/plugin")
		{
			pluginRoutes.GET("/catalog", pluginV2Ctrl.GetPluginCatalog)
			pluginRoutes.POST("/install", pluginV2Ctrl.InstallPlugin)
			pluginRoutes.POST("/:id/update", pluginV2Ctrl.UpdatePlugin)
			pluginRoutes.DELETE("/:id", pluginV2Ctrl.UninstallPlugin)
			// Plugin repositories: GitHub repositories next to the signed catalog (super admin).
			pluginRoutes.GET("/repositories", pluginV2Ctrl.ListPluginRepositories)
			pluginRoutes.POST("/repositories", pluginV2Ctrl.CreatePluginRepository)
			pluginRoutes.PATCH("/repositories/:id", pluginV2Ctrl.UpdatePluginRepository)
			pluginRoutes.DELETE("/repositories/:id", pluginV2Ctrl.DeletePluginRepository)
			pluginRoutes.POST("/repositories/:id/check", pluginV2Ctrl.CheckPluginRepository)

			pluginRoutes.POST("", pluginV2Ctrl.CreateOrUpdatePlugin)
			pluginRoutes.PUT("/:id", pluginV2Ctrl.CreateOrUpdatePlugin)
			pluginRoutes.GET("/manifest", pluginV2Ctrl.GetPluginManifest)
			pluginRoutes.GET("/:id/ui.js", pluginV2Ctrl.GetPluginUI)
			pluginRoutes.GET("", pluginV2Ctrl.ListPlugins)
			pluginRoutes.GET("/:id/archive", pluginV2Ctrl.DownloadPluginArchive)
			pluginRoutes.GET("/:id", pluginV2Ctrl.GetPluginStatus)

			pluginRoutes.GET("/platform", pluginV2Ctrl.GetPlatformInfo)

			pluginRoutes.POST("/:id/restart", pluginV2Ctrl.RestartPlugin)
			pluginRoutes.POST("/:id/stop", pluginV2Ctrl.StopPlugin)
			pluginRoutes.POST("/:id/start", pluginV2Ctrl.RestartPlugin)
		}

		// Plugin health check (no auth required, placed outside the authenticated group)
		systemRoutes.GET("/plugin/health", func(c echo.Context) error {
			return c.JSON(200, map[string]interface{}{
				"success": true,
				"message": "Plugin management API is healthy",
				"version": "v2.0.0",
				"endpoints": map[string]string{
					"catalog":       "GET /system/plugin/catalog",
					"install":       "POST /system/plugin/install",
					"update":        "POST /system/plugin/:id/update",
					"manifest":      "GET /system/plugin/manifest",
					"ui":            "GET /system/plugin/:id/ui.js",
					"create_update": "POST /system/plugin",
					"list":          "GET /system/plugin",
					"status":        "GET /system/plugin/:id",
					"archive":       "GET /system/plugin/:id/archive",
					"delete":        "DELETE /system/plugin/:id",
					"restart":       "POST /system/plugin/:id/restart",
					"stop":          "POST /system/plugin/:id/stop",
					"start":         "POST /system/plugin/:id/start",
				},
			})
		})
	}

	functionDirectEndpoint := router.Group("/function")
	functionDirectEndpoint.Use(server.PublicFunctionRouteAuthorize())
	{
		functionDirectEndpoint.POST("/:project_id/:fn_name", graphCtrl.FunctionExecute)
	}

	// PUBLIC ENDPOINTS
	filesCtrl := controller.NewFilesController(cfg, server.GetConcreteServer().(*resolver.GraphQLServer))
	publicProtectedEndpoint := router.Group("/secured")
	publicProtectedEndpoint.Use(graphCtrl.RedeemSubscriptionTicket)
	publicProtectedEndpoint.Use(server.Authorize())
	{
		fileRoutes := publicProtectedEndpoint.Group("/files")
		{
			fileRoutes.POST("/upload", filesCtrl.Upload)
			fileRoutes.GET("/list", filesCtrl.List)
			fileRoutes.POST("/delete", filesCtrl.Delete)
		}

		// rest api
		// POST creates a record. PUT /:id updates that record. A PUT or POST
		// with an explicit _id query remains an update for older clients.
		RegisterSecuredRESTRoutes(publicProtectedEndpoint, graphCtrl.RestToGraphQL)

		// graphql
		publicProtectedEndpoint.POST("/graphql", graphCtrl.PublicGraphQL)
		// realtime graphql subscriptions (auto-generated <model>Changed + broadcast)
		publicProtectedEndpoint.POST("/graphql/subscription-ticket", graphCtrl.IssueSubscriptionTicket)
		publicProtectedEndpoint.Any("/graphql/subscription", graphCtrl.PublicSubscriptionWrapHandler)
	}

	/*subsEndpoint := router.Group("/sub")
	subsEndpoint.Use(tokenService.Authorize())
	{
		// graphql
		subsEndpoint.POST("/graphql", echo.SubscriptionWrapHandler(subHandler))
	}*/

	/*mux := http.ServeMux{}
	mux.Handle("/subscription", subHandler)
	mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		fmt.Fprintf(writer, "Hello, %q", html.EscapeString(request.URL.Path))
	})

	go func() {
		fmt.Println("serving graphql subs on : 9090")
		err = http.ListenAndServe(":9090", &mux)
		if err != nil {
			panic(err)
		}
	}()*/

	if err := authCtrl.MountRemoteMCP(router, server.Authorize()); err != nil {
		return nil, err
	}

	payCtrl := controller.NewPaymentController(concreteServer)
	router.GET("/payment/:provider/:projectId/:transactionId", payCtrl.Review)
	router.POST("/payment/:provider/:projectId/:transactionId/proceed", payCtrl.Proceed)
	payPublic := router.Group("/system/v1/payments")
	payPublic.POST("/projects/:projectId/providers/:provider/webhook", payCtrl.Webhook)
	payPublic.GET("/projects/:projectId/providers/:provider/callback/:outcome", payCtrl.Callback)
	payPublic.POST("/projects/:projectId/providers/:provider/callback/:outcome", payCtrl.Callback)
	payAuth := router.Group("/system/v1/payments")
	payAuth.Use(server.Authorize())
	payAuth.GET("/projects/:projectId/providers", payCtrl.Providers)
	payAuth.POST("/projects/:projectId/providers/:provider/checkout", payCtrl.Checkout)
	payAuth.GET("/projects/:projectId/transactions", payCtrl.List)
	payAuth.GET("/projects/:projectId/transactions/:transactionId", payCtrl.GetTransaction)
	payAuth.POST("/projects/:projectId/transactions/:transactionId/reconcile", payCtrl.Reconcile)

	return router, nil
}

// PrintAllEchoRoutes prints all registered routes in the Echo instance
// This is the proper way to see all routes registered in Echo v4
func PrintAllEchoRoutes(e *echo.Echo) {
	fmt.Printf("\n🌐 [ECHO-ROUTES] Complete route listing:\n")
	fmt.Printf("%s\n", strings.Repeat("=", 80))

	routes := e.Routes()
	if len(routes) == 0 {
		fmt.Printf("❌ No routes registered in Echo\n")
	} else {
		fmt.Printf("✅ Total routes registered: %d\n\n", len(routes))

		// Group routes by prefix for better readability
		//systemRoutes := make([]*echo.Route, 0)
		//authRoutes := make([]*echo.Route, 0)
		pluginRoutes := make([]*echo.Route, 0)
		//publicRoutes := make([]*echo.Route, 0)
		//otherRoutes := make([]*echo.Route, 0)

		for _, route := range routes {
			switch {
			//case strings.HasPrefix(route.Path, "/system"):
			//	systemRoutes = append(systemRoutes, route)
			//case strings.HasPrefix(route.Path, "/auth"):
			//	authRoutes = append(authRoutes, route)
			case strings.HasPrefix(route.Path, "/plugin"):
				pluginRoutes = append(pluginRoutes, route)
				//case strings.HasPrefix(route.Path, "/secured"), strings.HasPrefix(route.Path, "/function"):
				//	publicRoutes = append(publicRoutes, route)
				//default:
				//	otherRoutes = append(otherRoutes, route)
			}
		}

		// Print each category
		//printRouteCategory("🔧 System Routes", systemRoutes)
		//printRouteCategory("🔐 Authentication Routes", authRoutes)
		printRouteCategory("🔌 Plugin Routes", pluginRoutes)
		//printRouteCategory("🌐 Public/Secured Routes", publicRoutes)
		//printRouteCategory("📝 Other Routes", otherRoutes)
	}

	fmt.Printf("%s\n", strings.Repeat("=", 80))
	fmt.Printf("🌐 [ECHO-ROUTES] End of complete route listing\n\n")
}

// RegisterSecuredRESTRoutes mounts model CRUD under a /secured group.
// POST creates. PUT /:id updates. An explicit _id query is also an update.
func RegisterSecuredRESTRoutes(g *echo.Group, handler echo.HandlerFunc) {
	g.GET("/rest/:pid/:model/:id/:relation", handler)
	g.GET("/rest/:pid/:model/:id", handler)
	g.GET("/rest/:pid/:model", handler)
	g.POST("/rest/:pid/:model/:id", handler)
	g.POST("/rest/:pid/:model", handler)
	g.PUT("/rest/:pid/:model/:id", handler)
	g.PUT("/rest/:pid/:model", handler)
	g.DELETE("/rest/:pid/:model/:id", handler)
	g.DELETE("/rest/:pid/:model", handler)
}

// printRouteCategory prints routes for a specific category
func printRouteCategory(title string, routes []*echo.Route) {
	if len(routes) > 0 {
		fmt.Printf("\n%s (%d routes):\n", title, len(routes))
		fmt.Printf("%s\n", strings.Repeat("-", 50))

		for i, route := range routes {
			fmt.Printf("%2d. %-6s %s", i+1, route.Method, route.Path)
			if route.Name != "" {
				fmt.Printf(" (name: %s)", route.Name)
			}
			fmt.Printf("\n")
		}
	}
}

/*// #todo implement log here, yea good idea !!
func clientInterceptor(
	ctx context.Context,
	method string,
	req interface{},
	reply interface{},
	cc *grpc.ClientConn,
	invoker grpc.UnaryInvoker,
	opts ...grpc.CallOption,
) error {
	start := time.Now()
	err := invoker(ctx, method, req, reply, cc, opts...) // <==
	fmt.Printf("invoke remote method=%s duration=%s error=%v", method,
		time.Since(start), err)
	return err
}*/
