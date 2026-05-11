package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/crypto/bcrypt"

	"todo-api/internal/auth"
	"todo-api/internal/model"
	"todo-api/internal/repository"
)

var emailRegex = regexp.MustCompile(`^[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}$`)

type AuthService struct {
	users  *repository.UserRepository
	tokens *repository.TokenRepository
	jwt    struct {
		secret         string
		accessTokenTTL time.Duration
		refreshTokenTTL time.Duration
	}
}

func NewAuthService(
	users *repository.UserRepository,
	tokens *repository.TokenRepository,
	jwtSecret string,
	accessTTL, refreshTTL time.Duration,
) *AuthService {
	s := &AuthService{users: users, tokens: tokens}
	s.jwt.secret = jwtSecret
	s.jwt.accessTokenTTL = accessTTL
	s.jwt.refreshTokenTTL = refreshTTL
	return s
}

func (s *AuthService) Register(ctx context.Context, req model.RegisterRequest) (*model.User, error) {
	if errs := validateRegister(req); len(errs) > 0 {
		return nil, &ValidationError{Fields: errs}
	}

	// Normalise
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	req.Username = strings.TrimSpace(req.Username)

	exists, err := s.users.ExistsByEmail(ctx, req.Email)
	if err != nil {
		return nil, fmt.Errorf("check email: %w", err)
	}
	if exists {
		return nil, &ValidationError{Fields: map[string]string{"email": "already in use"}}
	}

	exists, err = s.users.ExistsByUsername(ctx, req.Username)
	if err != nil {
		return nil, fmt.Errorf("check username: %w", err)
	}
	if exists {
		return nil, &ValidationError{Fields: map[string]string{"username": "already taken"}}
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}

	user := &model.User{
		Username:     req.Username,
		Email:        req.Email,
		PasswordHash: string(hash),
	}
	if err := s.users.Create(ctx, user); err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}
	return user, nil
}

func (s *AuthService) Login(ctx context.Context, req model.LoginRequest) (*model.AuthResponse, error) {
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))

	if req.Email == "" || req.Password == "" {
		return nil, &ValidationError{Fields: map[string]string{"credentials": "email and password required"}}
	}

	user, err := s.users.GetByEmail(ctx, req.Email)
	if err != nil {
		return nil, fmt.Errorf("fetch user: %w", err)
	}
	if user == nil {
		return nil, ErrInvalidCredentials
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		return nil, ErrInvalidCredentials
	}

	return s.issueTokens(ctx, user)
}

func (s *AuthService) Refresh(ctx context.Context, rawToken string) (*model.AuthResponse, error) {
	if rawToken == "" {
		return nil, &ValidationError{Fields: map[string]string{"refresh_token": "required"}}
	}

	rt, err := s.tokens.GetByToken(ctx, rawToken)
	if err != nil {
		return nil, fmt.Errorf("lookup token: %w", err)
	}
	if rt == nil || time.Now().After(rt.ExpiresAt) {
		return nil, ErrInvalidToken
	}

	// Rotate: delete old, issue new
	if err := s.tokens.Delete(ctx, rawToken); err != nil {
		return nil, fmt.Errorf("delete old token: %w", err)
	}

	user, err := s.users.GetByID(ctx, rt.UserID)
	if err != nil || user == nil {
		return nil, ErrInvalidToken
	}

	return s.issueTokens(ctx, user)
}

func (s *AuthService) Logout(ctx context.Context, refreshToken string) error {
	return s.tokens.Delete(ctx, refreshToken)
}

func (s *AuthService) LogoutAll(ctx context.Context, userID int64) error {
	return s.tokens.DeleteAllForUser(ctx, userID)
}

func (s *AuthService) ValidateAccessToken(token string) (*auth.Claims, error) {
	return auth.ValidateAccessToken(token, s.jwt.secret)
}

// issueTokens generates and persists a new access + refresh token pair.
func (s *AuthService) issueTokens(ctx context.Context, user *model.User) (*model.AuthResponse, error) {
	accessToken, err := auth.GenerateAccessToken(
		user.ID, user.Username, user.Email,
		s.jwt.secret, s.jwt.accessTokenTTL,
	)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", err)
	}

	rawRefresh, err := auth.GenerateRefreshToken()
	if err != nil {
		return nil, fmt.Errorf("generate refresh token: %w", err)
	}

	rt := &model.RefreshToken{
		UserID:    user.ID,
		Token:     rawRefresh,
		ExpiresAt: time.Now().Add(s.jwt.refreshTokenTTL),
	}
	if err := s.tokens.Create(ctx, rt); err != nil {
		return nil, fmt.Errorf("persist refresh token: %w", err)
	}

	return &model.AuthResponse{
		AccessToken:  accessToken,
		RefreshToken: rawRefresh,
		TokenType:    "Bearer",
		ExpiresIn:    int(s.jwt.accessTokenTTL.Seconds()),
	}, nil
}

// --- Validation ---

func validateRegister(req model.RegisterRequest) map[string]string {
	errs := map[string]string{}
	req.Username = strings.TrimSpace(req.Username)
	req.Email = strings.TrimSpace(req.Email)

	if len(req.Username) < 3 || len(req.Username) > 50 {
		errs["username"] = "must be 3–50 characters"
	}
	if !emailRegex.MatchString(req.Email) {
		errs["email"] = "invalid email address"
	}
	if err := validatePassword(req.Password); err != "" {
		errs["password"] = err
	}
	return errs
}

func validatePassword(p string) string {
	if len(p) < 8 {
		return "must be at least 8 characters"
	}
	var hasUpper, hasLower, hasDigit bool
	for _, r := range p {
		switch {
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsLower(r):
			hasLower = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
	}
	if !hasUpper || !hasLower || !hasDigit {
		return "must contain uppercase, lowercase, and a digit"
	}
	return ""
}

// --- Sentinel errors ---

var ErrInvalidCredentials = fmt.Errorf("invalid email or password")
var ErrInvalidToken = fmt.Errorf("invalid or expired token")

type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string {
	return "validation failed"
}
