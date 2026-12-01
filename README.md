# CSE 312 Project — Online Office Hours

## Overview

Online Office Hours is a real-time web application built using Go and the Gin web framework. It allows users to interact through shared online spaces and access features such as messaging, video calls, and AI-powered tutoring.

The application uses PostgreSQL for persistent data storage, Docker Compose to manage its services, and Nginx as a reverse proxy.

## Technologies Used

- **Go** – Backend programming language
- **Gin** – Web framework
- **PostgreSQL** – Relational database
- **Docker** – Containerization
- **Docker Compose** – Multi-container management
- **Nginx** – Reverse proxy
- **Gemini API** – AI-powered tutoring

## Prerequisites

Install the following before running the application:

- Docker Desktop
- Git
- A Google account and Gemini API key for AI tutoring functionality

## Setup Instructions

### 1. Clone the repository

```bash
git clone https://github.com/saanvi2222/CSE312-project.git
cd CSE312-project
```

### 2. Configure environment variables

The application uses environment variables for database credentials and external API integrations.

The repository includes an `.env.example` file containing the required variable names and example values.

Create your local `.env` file using the template.

**Windows Command Prompt:**

```cmd
copy .env.example .env
```

**macOS/Linux:**

```bash
cp .env.example .env
```

Open `.env` and configure the values:

| Variable | Description |
|---|---|
| `DB_USER` | PostgreSQL username |
| `DB_PASSWORD` | PostgreSQL password |
| `DB_NAME` | PostgreSQL database name |
| `GEMINI_API_KEY` | API key for AI tutoring |
| `GEMINI_MODEL` | Gemini model used by the application |
| `GEMINI_BACKUP_MODEL` | Optional backup Gemini model |
| `RESEND_API_KEY` | API key for email functionality |
| `TA_APPROVAL_EMAIL` | Email address used for TA approval notifications |

#### Gemini API Key Requirement

The AI Tutor features use Google's Gemini API. You must obtain your own Gemini API key through **Google AI Studio**.

1. Visit https://aistudio.google.com/apikey.
2. Sign in with your Google account.
3. Create an API key.
4. Copy the key into the `GEMINI_API_KEY` variable in your local `.env` file.

A Gemini API key is required to use the AI-powered tutoring functionality.

#### Resend API Key Requirement

The application also uses Resend for email functionality.

1. Visit https://resend.com/api-keys.
2. Create a Resend API key.
3. Add it to the `RESEND_API_KEY` variable in your `.env` file.

Configure `TA_APPROVAL_EMAIL` with the email address that should receive TA approval notifications.

**Important:** Never commit your `.env` file or API keys to GitHub. The `.env` file is excluded through `.gitignore`. Only `.env.example` is committed.

### 3. Build and start the application

From the project root, run:

```bash
docker compose up --build
```

Docker Compose starts the four application services:

1. **Nginx** – Reverse proxy that receives incoming HTTP requests.
2. **Go application** – Handles application routes and application functionality.
3. **Authentication server** – Handles registration, login, logout, and JWT issuance.
4. **PostgreSQL** – Stores application data persistently.

### 4. Access the application

Once all services have started, open:

**http://localhost:8080/**

The application's home page is served at `/`.

### 5. Verify the database connection

Visit:

```text
http://localhost:8080/health
```

A successful response indicates that the application is running and connected to PostgreSQL.

Example response:

```json
{
  "status": "healthy",
  "database": "connected",
  "database_time": "2026-11-21T00:00:00Z"
}
```

The database time will vary.

## Architecture

The application runs using Docker Compose with four separate services.

- **Nginx:** Acts as a reverse proxy and receives HTTP requests on port 8080 through its port 80 mapping. It routes authentication requests to the authentication server and other application requests to the Go application.
- **Go application:** Runs the main application using the Gin web framework. It handles application functionality and communicates with PostgreSQL.
- **Authentication server:** Runs separately from the main application and handles user registration, login, logout, and JWT generation.
- **PostgreSQL:** Stores application data and is accessible internally through the Docker network.

The application is accessible locally at `http://localhost:8080`. PostgreSQL is not exposed through a public host port.

## Database Persistence

PostgreSQL uses a Docker named volume to persist data across container restarts.

Stopping and restarting the application does not remove the stored database data.

To remove the containers without deleting persistent data:

```bash
docker compose down
```

To remove the containers and database volume:

```bash
docker compose down -v
```

**Warning:** Removing the database volume permanently deletes the persisted PostgreSQL data.

## Stopping the Application

If Docker Compose is running in the foreground, press `Ctrl + C`.

Then run:

```bash
docker compose down
```

## Objective 4: AI Tutor (AI and Machine Learning)

Our Objective 4 feature is an **AI tutor built into the live whiteboard**, powered by Google's Gemini API.

### What it does
- On the shared board, any student can pick a course topic and ask the AI tutor a question.
- **The question and the answer are shared with everyone on the board in real time**, over the same WebSocket used for drawing, so the whole study group learns from each answer. This is how the feature connects to Objective 3.
- The tutor also reads the text currently written on the board, so its hints match what the group is working on.
- There is also a private **Ask AI Tutor** page (`/ai-tutor`) for questions a student doesn't want to share.

### How it works: retrieval-augmented generation (RAG)
- When the app starts, it downloads the CSE 312 syllabus and every lecture slide deck from cse312.com and splits the decks into individual slides (`app/syllabus.go`, `app/lectures.go`).
- When a student asks about a topic, the server **retrieves only that topic's lecture slides**, labels each one, and sends them to Gemini with the question (`app/ai.go`).
- Gemini must base its answer on those slides and **cite the slides it used**. The server turns the citations into links that open the exact slide. The links come from the server's own slide list, never from the AI's text, so the AI cannot invent a fake source or a malicious link.
- A **Syllabus** topic answers questions about grading, exams and policies directly from the syllabus, and says so instead of guessing when the syllabus doesn't cover something.

### Guardrails
- The tutor gives hints and explanations, **not homework or project solutions**.
- Each user can ask one question every 10 seconds, and questions are limited to 500 characters.
- If Gemini is busy, the server retries and can switch to a backup model.
- Answers are displayed as plain text (`textContent`), so AI output can never inject HTML.

### Running it
The AI tutor needs a free Gemini API key from https://aistudio.google.com/apikey. Add it to `.env`:

    GEMINI_API_KEY=
    GEMINI_MODEL=gemini-3.5-flash-lite
    GEMINI_BACKUP_MODEL=gemini-3.8-flash

Without a key, the rest of the app works normally, and the tutor replies that it is not configured.

## Deployment

**Public Application URL:** https://live-officehours.duckdns.org

The application is deployed on a DigitalOcean server (Ubuntu) and served over HTTPS.

- **Domain:** `live-officehours.duckdns.org`, with a DNS record pointing to the server.
- **Reverse proxy:** Nginx, configured in `nginx/prod.conf`.
- **HTTPS:** a valid, free Let's Encrypt certificate obtained with Certbot. The certificate and its private key stay on the server in `/etc/letsencrypt` and are never committed to the repository.
- **Redirect:** all HTTP requests (port 80) are redirected to the same path on HTTPS (port 443).
- **WebSockets:** the whiteboard connects over WSS through Nginx.
- **Secrets:** API keys, database credentials, and the auth server's private key are kept in `.env` and Docker volumes on the server, never in the repository. The database port is not exposed to the internet.

### Running it

- **Locally (used for grading):** `docker compose up`, then open http://localhost:8080
- **On the server:** `docker compose -f docker-compose.yaml -f docker-compose.prod.yml up -d --build`

`docker-compose.prod.yml` only changes Nginx for production (ports 80 and 443, the HTTPS config and the certificates), so local development is unchanged.

---

Developed by Ebony, Saanvi and Chantal <3
