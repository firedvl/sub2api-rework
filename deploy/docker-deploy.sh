#!/bin/bash
# =============================================================================
# Sub2API Docker Deployment Preparation Script
# =============================================================================
# This script prepares deployment files for Sub2API:
#   - Downloads docker-compose.local.yml and .env.example
#   - Generates secure secrets (JWT_SECRET, TOTP_ENCRYPTION_KEY, POSTGRES_PASSWORD)
#   - Creates necessary data directories
#
# After running this script, you can start services with:
#   docker compose up -d
# =============================================================================

set -e

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# GitHub raw content base URL
GITHUB_RAW_URL="https://raw.githubusercontent.com/Wei-Shaw/sub2api/main/deploy"

# Print colored message
print_info() {
    echo -e "${BLUE}[INFO]${NC} $1"
}

print_success() {
    echo -e "${GREEN}[SUCCESS]${NC} $1"
}

print_warning() {
    echo -e "${YELLOW}[WARNING]${NC} $1"
}

print_error() {
    echo -e "${RED}[ERROR]${NC} $1"
}

# Generate random secret
generate_secret() {
    openssl rand -hex 32
}

# Check if command exists
command_exists() {
    command -v "$1" >/dev/null 2>&1
}

# Main installation function
main() {
    echo ""
    echo "=========================================="
    echo "  Sub2API Deployment Preparation"
    echo "=========================================="
    echo ""

    # Check if openssl is available
    if ! command_exists openssl; then
        print_error "openssl is not installed. Please install openssl first."
        exit 1
    fi

    # Never create new secrets for an existing deployment. The database keeps its old password, and
    # two-factor secrets cannot be read without the old key. find prints nothing for a directory it
    # cannot read, such as one owned by the postgres user, so that counts as in use too.
    if [ -e ".env" ] || [ -L ".env" ] || { [ -e "postgres_data" ] && [ -z "$(find postgres_data -maxdepth 0 -empty 2>/dev/null)" ]; }; then
        print_error "This directory already holds a deployment. Nothing was changed."
        print_info "Use the backup and update procedure for your existing deployment and Compose files."
        print_info "To start over, first move .env, data, postgres_data and redis_data somewhere safe."
        exit 1
    fi

    # Download docker-compose.local.yml and save as docker-compose.yml
    print_info "Downloading docker-compose.yml..."
    if command_exists curl; then
        curl -fsSL "${GITHUB_RAW_URL}/docker-compose.local.yml" -o docker-compose.yml
    elif command_exists wget; then
        wget -q "${GITHUB_RAW_URL}/docker-compose.local.yml" -O docker-compose.yml
    else
        print_error "Neither curl nor wget is installed. Please install one of them."
        exit 1
    fi
    print_success "Downloaded docker-compose.yml"

    # Download .env.example
    print_info "Downloading .env.example..."
    if command_exists curl; then
        curl -fsSL "${GITHUB_RAW_URL}/.env.example" -o .env.example
    else
        wget -q "${GITHUB_RAW_URL}/.env.example" -O .env.example
    fi
    print_success "Downloaded .env.example"

    # Generate .env file with auto-generated secrets
    print_info "Generating secure secrets..."
    echo ""

    # Generate secrets
    JWT_SECRET=$(generate_secret)
    TOTP_ENCRYPTION_KEY=$(generate_secret)
    POSTGRES_PASSWORD=$(generate_secret)

    # Create data directories
    print_info "Creating data directories..."
    mkdir -p data postgres_data redis_data
    print_success "Created data directories"

    # Keep secrets out of process arguments and publish only a complete file.
    (
        umask 077
        pending=$(mktemp .env.tmp.XXXXXXXX)
        trap 'rm -f "$pending"' EXIT
        trap 'exit 1' HUP INT TERM
        sed -f /dev/stdin .env.example >"$pending" <<EOF
s/^JWT_SECRET=.*/JWT_SECRET=${JWT_SECRET}/
s/^TOTP_ENCRYPTION_KEY=.*/TOTP_ENCRYPTION_KEY=${TOTP_ENCRYPTION_KEY}/
s/^POSTGRES_PASSWORD=.*/POSTGRES_PASSWORD=${POSTGRES_PASSWORD}/
EOF
        for key in JWT_SECRET TOTP_ENCRYPTION_KEY POSTGRES_PASSWORD; do
            if [[ ! ${!key} =~ ^[0-9a-f]{64}$ ]] ||
                [ "$(grep -c "^$key=" "$pending")" != 1 ] ||
                [ "$(grep "^$key=" "$pending")" != "$key=${!key}" ]; then
                print_error "Could not generate a unique $key entry. Check the template."
                exit 1
            fi
        done
        # A same-directory hard link cannot replace a concurrent installer's file.
        if [ -e .env ] || [ -L .env ] || ! ln "$pending" .env; then
            print_error "Could not create .env. Check for an existing deployment."
            exit 1
        fi
    )
    echo ""

    # Display completion message
    echo "=========================================="
    echo "  Preparation Complete!"
    echo "=========================================="
    echo ""
    echo "Generated credentials are stored privately in .env."
    echo ""
    print_warning "These credentials have been saved to .env file."
    print_warning "Please keep them secure and do not share publicly!"
    echo ""
    echo "Directory structure:"
    echo "  docker-compose.yml        - Docker Compose configuration"
    echo "  .env                      - Environment variables (generated secrets)"
    echo "  .env.example              - Example template (for reference)"
    echo "  data/                     - Application data (will be created on first run)"
    echo "  postgres_data/            - PostgreSQL data"
    echo "  redis_data/               - Redis data"
    echo ""
    echo "Next steps:"
    echo "  1. (Optional) Edit .env to customize configuration"
    echo "  2. Start services:"
    echo "     docker compose up -d"
    echo ""
    echo "  3. View logs:"
    echo "     docker compose logs -f sub2api"
    echo ""
    echo "  4. Access Web UI:"
    echo "     http://localhost:8080"
    echo ""
    print_info "Unset admin email/password are generated on first startup."
    print_info "Read data/admin-bootstrap.json privately, then remove it after securing the credentials."
    echo ""
}

# Run main function
main "$@"
