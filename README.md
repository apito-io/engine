<p align="center">
  <img src="https://raw.githubusercontent.com/apito-io/engine/main/docs/cover-photo.png" alt="Apito Logo" />
</p>

# Apito Engine

**The open-source GraphQL & REST backend for your database.**

Apito Engine is a self-hosted GraphQL stack. You run it on infrastructure you control. When you want managed hosting, sync the same project to Apito Cloud.

Licensed under AGPL-3.0. You can use, modify and self-host it. If you run a modified version as a network service, you must publish your changes under AGPL-3.0. A commercial license is available from Apito LLC. Releases v1.8.26 to v1.8.30 remain FSL-1.1-ALv2; see LICENSING.md.

<p align="center">
  <a href="https://apito.io?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-website"><strong>Website</strong></a> ·
  <a href="https://apito.io/docs?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs"><strong>Documentation</strong></a> ·
  <a href="https://discord.gg/Xb7p2ddC6E"><strong>Discord</strong></a>
</p>

<p align="center">
  <a href="https://github.com/apito-io/engine/blob/main/LICENSE">
    <img src="https://img.shields.io/badge/license-AGPL--3.0-blue.svg" alt="AGPL-3.0" />
  </a>
  <a href="https://github.com/apito-io/engine/releases">
    <img src="https://img.shields.io/github/v/release/apito-io/engine" alt="Release" />
  </a>
  <a href="https://goreportcard.com/report/github.com/apito-io/engine">
    <img src="https://goreportcard.com/badge/github.com/apito-io/engine" alt="Go Report Card" />
  </a>
  <a href="https://github.com/apito-io/engine/actions">
    <img src="https://github.com/apito-io/engine/workflows/Build%20and%20Release/badge.svg" alt="Build Status" />
  </a>
</p>

---

## Features

- **GraphQL APIs** - Connect your database and get a GraphQL API. [Docs](https://apito.io/docs?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- **Plugins** - Extend the engine with Go plugins and HashiCorp plugins. [Docs](https://apito.io/docs/developing-plugins/first-plugin/?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- **Databases** - SQLite, PostgreSQL, MySQL, MariaDB, and MongoDB. [Docs](https://apito.io/docs/platform/database-design/?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- **Authentication** - JWT auth and API keys. [Docs](https://apito.io/docs/platform/auth/?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- **Subscriptions** - WebSocket GraphQL subscriptions. [Docs](https://apito.io/docs?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- **Functions** - Function execution inside GraphQL queries and mutations. [Docs](https://apito.io/docs/platform/functions/?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- **File Storage** - File upload and management. [Docs](https://apito.io/docs/platform/files/?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- **📊 Admin Dashboard** - Comprehensive dashboard for schema management, data browsing, and analytics.

### 🎯 Apito Console

<table>
<tr>
<td align="center" width="33%">

**📋 Model Management**  
<kbd><img src="https://apito.io/media/shikho_website_v2_8ma77/30RCY24Q15_Apito_Console___Model.png" alt="Apito Console - Model" width="100%"/></kbd>  
_Design your data models with an intuitive visual editor_

</td>
<td align="center" width="33%">

**📝 Content Management**  
<kbd><img src="https://apito.io/media/shikho_website_v2_8ma77/1ZGH5QE8U5_Apito_Console___Content.png" alt="Apito Console - Content" width="100%"/></kbd>  
_Manage your content with a powerful admin interface_

</td>
<td align="center" width="33%">

**🚀 API Explorer**  
<kbd><img src="https://apito.io/media/shikho_website_v2_8ma77/IN1TXKJPX5_Apito_Console___API.png" alt="Apito Console - API" width="100%"/></kbd>  
_Test and explore your GraphQL APIs in real-time_

</td>
</tr>
</table>

> **Watch "releases"** of this repo to get notified of major updates.

## Quick Start

### Install

```bash
curl -fsSL https://get.apito.io/install.sh | bash
apito start
```

The install script, after a successful install, sends one `cli_install` event to telemetry.apito.io. The event carries the OS, CPU architecture and CLI version, plus a random ID that is generated fresh on every install. It does not send a hostname, an IP, a path or a username. The event is skipped when `DO_NOT_TRACK=1` or `APITO_TELEMETRY=0` is set, and when the script detects CI (`CI`, `GITHUB_ACTIONS` or `GITLAB_CI`). The CLI has a separate telemetry setting in `~/.apito/telemetry.json`. The first `apito start` asks whether to send anonymous CLI usage to Apito. This install event is not the only telemetry.

The console is at http://localhost:4055. The engine API is at http://localhost:5055.

`apito start` pulls `ghcr.io/apito-io/studio`.

## Advanced: build from source

Requires Go 1.25.4.

```bash
git clone https://github.com/apito-io/engine
cd engine
go run .
```

The engine listens on http://localhost:5051. `GET /health` returns `{"status":"ok"}`.

The first run writes a 32-byte key to `.apito/branka.key` and later runs reuse it. Do not commit that file. If `BRANKA_KEY` is set and is not 32 bytes, the process exits with `BRANKA_KEY must be exactly 32 bytes`. Use another port by setting `SERVE_PORT`. Leave port 5050 for an existing local engine.

The first boot prints the admin email and a generated password. Save the password. This README does not include one.

## How it works

Apito Engine is a GraphQL-first stack with a plugin architecture.

### Architecture

Apito Engine uses a modern, cloud-native layout built for scalability:

```mermaid
graph TB
    Client[🌐 Client Applications<br/>Web, Mobile, Desktop]

    subgraph "🔥 Apito Engine"
        Router[🌐 Echo Router<br/>HTTP/WebSocket Server]
        Auth[🔐 Auth Service<br/>JWT + API Keys]
        GraphQL[🧠 GraphQL layer<br/>Schema + Resolvers]
        Realtime[⚡ Real-time layer<br/>WebSocket Subscriptions]
        Storage[📁 Storage Service<br/>File Management]

        subgraph "🔌 Plugin System"
            GoPlugins[⚡ Go Plugins<br/>High Performance<br/>.so files]
            HCPlugins[🛡️ HashiCorp Plugins<br/>Separate process<br/>Cross-language]
        end

        subgraph "🗄️ Database Layer"
            DBDrivers[Database Drivers<br/>Connection Pooling]
            MongoDB[(🟠 MongoDB)]
            PostgreSQL[(🐘 PostgreSQL)]
            MySQL[(🐬 MySQL)]
            MariaDB[(🦭 MariaDB)]
            SQLite[(📄 SQLite)]
        end

        subgraph "💾 Cache Layer"
            Redis[(🔴 Redis<br/>Cache & Sessions)]
            KVStore[Key-Value Store]
        end
    end

    subgraph "🔧 External Services"
        S3[☁️ AWS S3<br/>File Storage]
        Monitoring[📊 Monitoring<br/>Sentry, Metrics]
        CDN[🌍 CDN<br/>Static Assets]
    end

    %% Client to Apito Engine
    Client --> Router

    %% Router routing
    Router --> Auth
    Router --> GraphQL
    Router --> Realtime
    Router --> Storage

    %% Auth flow
    Auth --> Redis

    %% GraphQL to plugins
    GraphQL --> GoPlugins
    GraphQL --> HCPlugins

    %% Database connections
    GoPlugins --> DBDrivers
    HCPlugins --> DBDrivers
    GraphQL --> DBDrivers

    %% Database types
    DBDrivers --> MongoDB
    DBDrivers --> PostgreSQL
    DBDrivers --> MySQL
    DBDrivers --> MariaDB
    DBDrivers --> SQLite
    DBDrivers --> SQLite

    %% Cache connections
    GraphQL --> Redis
    Auth --> KVStore

    %% External services
    Storage --> S3
    Router --> Monitoring
    Storage --> CDN

    %% Styling
    classDef openCoreNode fill:#ff6b6b,stroke:#ffffff,stroke-width:2px,color:#ffffff
    classDef database fill:#4ecdc4,stroke:#ffffff,stroke-width:2px,color:#ffffff
    classDef plugin fill:#ffe66d,stroke:#ffffff,stroke-width:2px,color:#000000
    classDef external fill:#a8e6cf,stroke:#ffffff,stroke-width:2px,color:#000000

    class Router,Auth,GraphQL,Realtime,Storage openCoreNode
    class MongoDB,PostgreSQL,MySQL,MariaDB,SQLite database
    class GoPlugins,HCPlugins plugin
    class S3,Monitoring,CDN external
```

**Core Components:**

- **🧠 GraphQL layer** - Built with [`graphql-go/graphql`](https://github.com/graphql-go/graphql) for dynamic schema generation and high-performance query execution
- **🌐 Echo Router** - High-performance HTTP router with middleware for REST endpoints and GraphQL over HTTP
- **🔌 Plugin System** - Dual architecture supporting both Go built-in plugins (`.so` files) and HashiCorp plugins that run in a separate process
- **Database drivers** - SQLite, PostgreSQL, MySQL, MariaDB, and MongoDB, with connection pooling and transactions
- **🔐 Auth Service** - JWT-based authentication with RSA signing, API keys, and session management
- **⚡ Real-time layer** - WebSocket-based subscriptions for live data updates
- **📁 Storage Service** - File upload and management with multiple backend support

### Plugin Architecture

The dual plugin system combines:

#### Go Built-in Plugins (High Performance)

- **Shared Memory** - Direct memory access for maximum performance
- **Type Safety** - Compile-time type checking and Go's strong typing
- **Fast Execution** - No serialization overhead for critical operations

```go
// Example Go plugin
package main

import "github.com/apito-io/engine/interfaces"

var MyPlugin interfaces.NormalPluginInterface = &UploadPlugin{}

type UploadPlugin struct{}

func (p *UploadPlugin) ExecuteFunction(params map[string]interface{}) (interface{}, error) {
    // High-performance plugin logic
    return result, nil
}
```

#### HashiCorp Plugins

- **Separate process** - Plugins run in a separate process
- **Crash Recovery** - Automatic restart on plugin failures
- **Language Agnostic** - Support for Go, JavaScript, Python, and more

```go
// Example HashiCorp plugin
func main() {
    plugin := &MyHashiCorpPlugin{}

    hcplugin.Serve(&hcplugin.ServeConfig{
        HandshakeConfig: plugins.HandshakeConfig,
        Plugins: map[string]hcplugin.Plugin{
            "my_plugin": &plugins.HashiCorpPluginRPC{Impl: plugin},
        },
        GRPCServer: hcplugin.DefaultGRPCServer,
    })
}
```

## Client Libraries

| Language | Admin SDK | Plugin SDK |
| --- | --- | --- |
| JavaScript | [js-admin-sdk](https://github.com/apito-io/js-admin-sdk) | [js-plugin-build-sdk](https://github.com/apito-io/js-plugin-build-sdk) |
| Go | [go-admin-sdk](https://github.com/apito-io/go-internal-sdk) | [go-apito-plugin-sdk](https://github.com/apito-io/go-apito-plugin-sdk) |
| Flutter | [flutter_admin_sdk](https://github.com/apito-io/flutter_admin_sdk) | |

## Examples

### Creating Your First API

1. Sign in to the Console at `http://localhost:4055/auth/login` with the email and generated password printed by `apito start`. Create a project, add a model `note` with a `title` field, and publish it under **Project Settings → Schema Changes**, then open **Project Settings → Roles & Permissions → `api` → Edit**, set **Read** on `note` to **All records** (and **Create** to **All records** if writing via API), and save.
2. Connect the CLI and mint a non-admin project key:

```bash
apito login local --kind local
apito key project create --name my-app --role api --project <project-id>
```

3. Call your generated REST or GraphQL API (add a record in **Content → note** or grant **Create** on `note` first):

```bash
curl -s http://localhost:5055/secured/rest/<project-id>/note \
  -H "X-Apito-Key: <your-ak-key>"
```

### GraphQL Subscription Example

Events arrive whenever a `note` record is created, updated, or deleted (for example when an admin writes from **Content → note** or via API):

```graphql
# Subscribe to record changes over graphql-transport-ws
subscription {
  noteChanged(events: [CREATED, UPDATED, DELETED]) {
    event
    id
    model
    node
  }
}
```

### Plugin Development

Create custom functionality with minimal code:

```go
// main.go - Simple function plugin
package main

import (
    sdk "github.com/apito-io/go-apito-plugin-sdk"
)

func main() {
    // Initialize plugin
    plugin := sdk.Init("image-processor", "1.0.0", "your-api-key")

    // Register a custom function
    plugin.RegisterFunction("processImage", func(args map[string]interface{}) (interface{}, error) {
        imageUrl := args["url"].(string)
        // Process image logic here
        return map[string]interface{}{
            "processedUrl": processedUrl,
            "thumbnails": thumbnails,
        }, nil
    })

    // Register GraphQL mutation
    plugin.RegisterMutation("uploadImage", map[string]interface{}{
        "type": "ImageUploadResult",
        "args": map[string]interface{}{
            "file": sdk.NonNull(sdk.Upload),
            "size": sdk.StringArg(),
        },
        "resolve": "processImage",
    })

    // Start plugin
    plugin.Serve()
}
```

## Configuration

Apito can be configured via environment variables or `.env` file:

```env
# Database Configuration (choose one)
DATABASE_ENGINE=sqlite    # sqlite | postgresql | mysql | mariadb | mongodb

# MongoDB Configuration
DATABASE_HOST=localhost     # For Atlas: your-cluster.mongodb.net
DATABASE_PORT=27017         # Leave empty for MongoDB Atlas (uses SRV)
DATABASE_NAME=apito
DATABASE_USERNAME=admin     # Usually 'admin' for MongoDB
DATABASE_PASSWORD=password

# Other Database Ports
# DATABASE_PORT=5432        # PostgreSQL
# DATABASE_PORT=3306        # MySQL/MariaDB

# Server Configuration
PORT=5055
HOST=0.0.0.0
ENV=development

# Authentication
PRIVATE_KEY_PATH=keys/private.key
PUBLIC_KEY_PATH=keys/public.key
JWT_TTL=24h

# Storage
STORAGE_ENGINE=local
STORAGE_PATH=./uploads

# Plugins
PLUGIN_DIR=./plugins
ENABLE_PLUGIN_SYSTEM=true

# Optional Services
REDIS_HOST=localhost
REDIS_PORT=6379
SENTRY_DSN=your-sentry-dsn
```

## Development

### Plugin Development

```bash
# Create a new plugin
mkdir plugins/my-plugin
cd plugins/my-plugin

# Initialize with SDK
go mod init my-plugin
go get github.com/apito-io/go-apito-plugin-sdk

# Build plugin
go build -o my-plugin.so -buildmode=plugin .

# Or build HashiCorp plugin
go build -o my-plugin ./main.go
```

## Contributing

We welcome contributions! Please see our [Contributing Guide](CONTRIBUTING.md) for details.

### Development Workflow

1. Fork the repository
2. Create a feature branch: `git checkout -b feature/amazing-feature`
3. Make your changes and add tests
4. Run the test suite: `make test`
5. Commit your changes: `git commit -m 'Add amazing feature'`
6. Push to the branch: `git push origin feature/amazing-feature`
7. Open a Pull Request

## Community & Support

- **Discord** - [Discord](https://discord.gg/Xb7p2ddC6E)
- **GitHub Issues** - [GitHub Issues](https://github.com/apito-io/engine/issues)
- **Documentation** - [apito.io/docs](https://apito.io/docs?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- **Security** - Report security issues to [security@apito.io](mailto:security@apito.io)

## Documentation

For documentation, visit [apito.io/docs](https://apito.io/docs?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs).

- [Quick start](https://apito.io/docs/quick-start/?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- [Plugins](https://apito.io/docs/developing-plugins/first-plugin/?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- [Databases](https://apito.io/docs/platform/database-design/?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- [Authentication](https://apito.io/docs/platform/auth/?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- [GraphQL](https://apito.io/docs?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)
- [Functions](https://apito.io/docs/platform/functions/?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-docs)

## License

Licensed under AGPL-3.0. You can use, modify and self-host it. If you run a modified version as a network service, you must publish your changes under AGPL-3.0. A commercial license is available from Apito LLC. Releases v1.8.26 to v1.8.30 remain FSL-1.1-ALv2; see LICENSING.md.

## Badges

**Built with Apito**

[![Built with Apito](https://img.shields.io/badge/Built%20with-Apito-FF4081?style=flat&logo=graphql)](https://apito.io?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-website)

```markdown
[![Built with Apito](https://img.shields.io/badge/Built%20with-Apito-FF4081?style=flat&logo=graphql)](https://apito.io?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-website)
```

**Powered by Apito**

[![Powered by Apito](https://img.shields.io/badge/Powered%20by-Apito-FF4081?style=for-the-badge&logo=graphql)](https://apito.io?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-website)

```markdown
[![Powered by Apito](https://img.shields.io/badge/Powered%20by-Apito-FF4081?style=for-the-badge&logo=graphql)](https://apito.io?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-website)
```

---

<p align="center">
  Made with ❤️ by the Apito team and contributors
</p>

<p align="center">
  <a href="https://apito.io?utm_source=github&utm_medium=referral&utm_campaign=oss-launch&utm_content=readme-website">Website</a> ·
  <a href="https://www.linkedin.com/company/apito-io">LinkedIn</a> ·
  <a href="https://github.com/apito-io">GitHub</a>
</p>
