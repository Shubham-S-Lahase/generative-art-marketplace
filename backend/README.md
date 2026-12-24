# GenArt Pro Backend

High-performance Go backend for the generative art marketplace.

## Features

- **RESTful API** with comprehensive endpoints
- **JWT Authentication** with secure token handling
- **MongoDB Integration** with optimized queries
- **WebSocket Support** for real-time collaboration
- **Middleware Stack** for auth, CORS, and logging
- **Clean Architecture** with separation of concerns
- **Mature-content tagging and opt-in filtering** across public artwork browsing
- **Community generative templates** stored server-side and available to signed-in and anonymous creators

## Tech Stack

- Go 1.21
- Gin (HTTP framework)
- MongoDB Driver
- JWT for authentication
- WebSocket support
- Docker containerization

## Getting Started

### Prerequisites

- Go 1.21+
- MongoDB 7+
- Git

### Installation

```bash
# Clone the repository
git clone <repository-url>
cd generative-art-marketplace/backend

# Install dependencies
go mod tidy

# Copy environment file
cp env.example .env

# Edit environment variables
nano .env

# Run the server
go run cmd/main.go
```

### Environment Variables

```env
PORT=8080
MONGODB_URI=mongodb://localhost:27017
MONGODB_DATABASE=generative_art_marketplace
JWT_SECRET=your-super-secret-jwt-key
GIN_MODE=debug
SMTP_HOST=localhost
SMTP_PORT=1025
SMTP_USERNAME=
SMTP_PASSWORD=
SMTP_FROM=noreply@localhost
FRONTEND_URL=http://localhost:5173
ADMIN_EMAILS=admin@example.com
```

Password reset emails use SMTP with STARTTLS for non-local servers. For local
development, start Mailpit and view captured emails at `http://localhost:8025`:

```bash
docker run --rm -p 1025:1025 -p 8025:8025 axllent/mailpit
```

Set `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM`, and
`FRONTEND_URL` for your deployment. The reset token is only sent in the email
link and is stored as a hash.

The report review page is available at `/admin/reports`. Set `ADMIN_EMAILS` to
a comma-separated list of existing account email addresses, then restart the
backend and sign in with one of those accounts. Access is checked by the API;
hiding the page link in the frontend is not the security boundary. Admins can
resolve or dismiss reports, hide reported artwork, or delete reported comments
and their replies. The `/admin/verifications` page reviews creator requests;
approved users receive a verified badge on their public profile. Rejected users
can submit a revised request from their own profile. The badge represents
manual review of the submitted creator statement and public profile; it is not
government-ID or legal identity verification.
Artwork owners can select up to 100 items on their profile to publish,
unpublish, change mature-content flags, add or remove a tag, or delete them in
bulk. Bulk actions first verify every selected item belongs to the requester.
Artwork owners can also view up to 50 saved versions on the artwork detail
page and restore an earlier state. Before a metadata edit or restore, the
current artwork state is saved as a reversible snapshot.
Artwork creation checks the authenticated owner's parameters for exact hashes
and reports very similar deterministic parameter sets before saving. This is
non-blocking for intentionally similar or remixed artwork; exact duplicates can
only be saved after the creator confirms the warning.
Owners can export up to 100 selected profile artworks as a ZIP containing each
image plus JSON metadata and a manifest.
Exports can include a configurable text watermark in PNG/SVG creator exports or
as a text layer on decodable PNG, JPEG, GIF, and WebP files in batch ZIP exports.
The Art Creator lists community templates from the server and lets signed-in
creators publish their own templates for other users to apply.
User reports can be reviewed, but account suspension is not currently supported.

## API Documentation

### Authentication Endpoints

#### POST /api/v1/auth/register
Register a new user account.

**Request Body:**
```json
{
  "username": "string",
  "email": "string", 
  "password": "string"
}
```

#### POST /api/v1/auth/login
Login with email and password.

**Request Body:**
```json
{
  "email": "string",
  "password": "string"
}
```

### Artwork Endpoints

#### GET /api/v1/artworks
List artworks with pagination and filtering.

**Query Parameters:**
- `page` - Page number (default: 1)
- `limit` - Items per page (default: 20)
- `category` - Filter by category
- `sort` - Sort by: recent, popular, likes

#### POST /api/v1/artworks
Create a new artwork (authentication required).

**Request Body:**
```json
{
  "title": "string",
  "description": "string",
  "parameters": {
    "colors": ["#ff0000", "#00ff00"],
    "pattern": "spiral",
    "complexity": 5
  },
  "tags": ["abstract", "colorful"],
  "isPublic": true
}
```

#### GET /api/v1/artworks/:id
Get artwork details by ID.

#### PUT /api/v1/artworks/:id
Update artwork (authentication required, owner only).

#### DELETE /api/v1/artworks/:id
Delete artwork (authentication required, owner only).

### Generative Template Endpoints

#### GET /api/v1/presets
List public community templates. Authenticated users also receive their private
templates. Each template includes its parameters and publication status.

#### POST /api/v1/presets
Save a template (authentication required). Set `isPublic` to `true` to publish
it to the community.

```json
{
  "name": "Sunset Spiral",
  "parameters": {
    "colors": ["#ff6b6b", "#4ecdc4"],
    "pattern": "spiral",
    "complexity": 6
  },
  "isPublic": true
}
```

Template names are limited to 60 characters. Only the creator can delete a
saved template or change its visibility.

#### PATCH /api/v1/presets/:id
Publish or unpublish a template (authentication required, creator only).

```json
{
  "isPublic": false
}
```

#### DELETE /api/v1/presets/:id
Delete a template (authentication required, creator only).

### Checkout Endpoints

#### POST /api/v1/purchases/batch
Record one simulated checkout for 1–50 unique artworks (authentication
required). The server validates each artwork and license, recalculates prices,
and uses the idempotency key to make retries safe. If a race or database error
stops checkout partway through, the response reports the completed count and
recorded purchases; retry with the same idempotency key to resume safely.

```json
{
  "idempotencyKey": "checkout-uuid",
  "items": [
    { "artworkId": "65a000000000000000000001", "license": "standard" },
    { "artworkId": "65a000000000000000000002", "license": "commercial" }
  ]
}
```

Checkout is simulated in development and does not charge a payment method.

### Artwork Offers

#### POST /api/v1/artworks/:id/offers
Submit an offer on a public artwork listing (authentication required). The offer
must be below the asking price and use a license offered by the seller. Offers
expire after seven days.

```json
{
  "amount": 75,
  "license": "commercial",
  "message": "I would like to license this for a client project."
}
```

#### GET /api/v1/me/offers?direction=sent|received
List the authenticated user's sent or received offers.

#### PATCH /api/v1/offers/:id
Respond to an offer (authentication required). Sellers may `accept`, `reject`,
or `counter` a pending offer. Buyers may `accept_counter` or `withdraw` an
active offer. A counter request includes `counterAmount` and an optional
`counterMessage`.

After an offer is accepted, the buyer can use its `offerId` with
`GET /api/v1/artworks/:id/checkout-quote` and
`POST /api/v1/artworks/:id/purchase`. The server verifies the buyer, artwork,
license, offer status, and expiry, then records the agreed amount rather than a
client-supplied price. An accepted offer can be purchased only once. Checkout
remains simulated and does not charge a payment method.

### User Endpoints

#### GET /api/v1/users/:username
Get user profile by username.

#### GET /api/v1/users/:username/artworks
Get artworks by specific user.

#### POST /api/v1/users/:id/follow
Follow a user (authentication required).

#### DELETE /api/v1/users/:id/follow
Unfollow a user (authentication required).

### Live Session Endpoints

#### GET /api/v1/sessions
List active live sessions.

#### POST /api/v1/sessions
Create a new live session (authentication required).

#### POST /api/v1/sessions/:id/join
Join a live session (authentication required).

#### POST /api/v1/sessions/:id/leave
Leave a live session (authentication required).

### WebSocket Events

Connect to `/ws` with authentication header.

**Events:**
- `session:join` - Join a collaborative session
- `session:leave` - Leave a session
- `session:message` - Send chat message
- `session:parameter-change` - Update art parameters

## Project Structure

```
backend/
├── cmd/                    # Application entry points
│   └── main.go            # Main server application
├── internal/              # Private application code
│   ├── api/               # API layer
│   │   ├── handlers/      # HTTP request handlers
│   │   ├── middleware/    # HTTP middleware
│   │   └── routes/        # Route definitions
│   ├── models/            # Data models
│   ├── services/          # Business logic
│   └── websocket/         # WebSocket handling
├── pkg/                   # Public libraries
│   ├── auth/              # Authentication utilities
│   ├── database/          # Database connection
│   └── generator/         # Art generation utilities
├── migrations/            # Database migrations
├── config/                # Configuration files
├── go.mod                 # Go dependencies
├── go.sum                 # Dependency checksums
├── Dockerfile            # Container definition
└── README.md             # This file
```

## Database Schema

### Users Collection
```json
{
  "_id": "ObjectId",
  "username": "string",
  "email": "string", 
  "password": "string (hashed)",
  "profile": {
    "firstName": "string",
    "lastName": "string",
    "bio": "string",
    "avatar": "string",
    "location": "string"
  },
  "stats": {
    "artworksCreated": "number",
    "totalViews": "number",
    "followersCount": "number"
  },
  "createdAt": "datetime",
  "updatedAt": "datetime"
}
```

### Artworks Collection
```json
{
  "_id": "ObjectId",
  "title": "string",
  "description": "string",
  "userId": "ObjectId",
  "parameters": {
    "colors": ["string"],
    "pattern": "string",
    "complexity": "number"
  },
  "metrics": {
    "views": "number",
    "likes": "number",
    "comments": "number"
  },
  "tags": ["string"],
  "isPublic": "boolean",
  "createdAt": "datetime",
  "updatedAt": "datetime"
}
```

## Development

### Running Tests
```bash
go test ./...
```

### Building for Production
```bash
go build -o bin/server cmd/main.go
```

### Docker Development
```bash
# Build image
docker build -t genart-backend .

# Run container
docker run -p 8080:8080 genart-backend
```

## Performance

- **MongoDB Indexing** for optimized queries
- **Connection Pooling** for database efficiency
- **JWT Caching** for reduced auth overhead
- **Middleware Optimization** for request processing
- **WebSocket Scaling** for real-time features

## Security

- **Password Hashing** with bcrypt
- **JWT Token Validation** on protected routes
- **Input Sanitization** and validation
- **CORS Configuration** for cross-origin requests
- **Rate Limiting** (configurable)

## Monitoring

- **Health Check** endpoint at `/health`
- **Structured Logging** with configurable levels
- **Error Tracking** and reporting
- **Performance Metrics** collection

## Deployment

### Docker Compose
```bash
docker-compose up -d
```

### Cloud Deployment
- Compatible with AWS, GCP, Azure
- Railway, Render, Heroku ready
- Environment-based configuration

## Contributing

1. Fork the repository
2. Create a feature branch
3. Write tests for new features
4. Ensure all tests pass
5. Submit a pull request

## License

MIT License - see LICENSE file for details.
