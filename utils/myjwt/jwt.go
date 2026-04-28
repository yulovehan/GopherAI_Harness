package myjwt

import (
	"GopherAI/config"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

type Claims struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

func GenerateToken(id int64, username string) (string, error) {
	claims := Claims{
		ID:       id,
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Duration(config.GetConfig().ExpireDuration) * time.Hour)),
			Issuer:    config.GetConfig().Issuer,
			Subject:   config.GetConfig().Subject,
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}

	// 生成 token， 创建 Header + Payload
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	// 生成签名，用 Key 对 Header + Payload 进行签名
	return token.SignedString([]byte(config.GetConfig().Key))
}

// ParseToken 解析Token, 把前端传的JWT解析出来，并验证是否合法
func ParseToken(token string) (string, bool) {
	claims := new(Claims)
	t, err := jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (interface{}, error) {
		return []byte(config.GetConfig().Key), nil
	})
	// !t.Valid检测token是否合法
	if !t.Valid || err != nil || claims == nil {
		return "", false
	}
	return claims.Username, true
}
