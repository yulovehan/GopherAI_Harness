package config

import (
	"log"

	"github.com/BurntSushi/toml"
)

type MainConfig struct {
	Port    int    `toml:"port"`
	AppName string `toml:"appName"`
	Host    string `toml:"host"`
}

type EmailConfig struct {
	Authcode string `toml:"authcode"`
	Email    string `toml:"email" `
}

type RedisConfig struct {
	RedisPort     int    `toml:"port"`
	RedisDb       int    `toml:"db"`
	RedisHost     string `toml:"host"`
	RedisPassword string `toml:"password"`
}

type MysqlConfig struct {
	MysqlPort         int    `toml:"port"`
	MysqlHost         string `toml:"host"`
	MysqlUser         string `toml:"user"`
	MysqlPassword     string `toml:"password"`
	MysqlDatabaseName string `toml:"databaseName"`
	MysqlCharset      string `toml:"charset"`
}

type JwtConfig struct {
	ExpireDuration int    `toml:"expire_duration"`
	Issuer         string `toml:"issuer"`
	Subject        string `toml:"subject"`
	Key            string `toml:"key"`
}

type Rabbitmq struct {
	RabbitmqPort     int    `toml:"port"`
	RabbitmqHost     string `toml:"host"`
	RabbitmqUsername string `toml:"username"`
	RabbitmqPassword string `toml:"password"`
	RabbitmqVhost    string `toml:"vhost"`
}

type RagModelConfig struct {
	RagEmbeddingModel string `toml:"embeddingModel"`
	RagChatModelName  string `toml:"chatModelName"`
	RagDocDir         string `toml:"docDir"`    // 指定 知识文档目录
	RagBaseUrl        string `toml:"baseUrl"`   // 指定 模型服务 API 地址
	RagDimension      int    `toml:"dimension"` // 指定 向量维度 必须与 Embedding模型输出维度一致
	RagRerankModel    string `toml:"rerankModel"`
	RagRerankEnabled  bool   `toml:"rerankEnabled"`
}

type VoiceServiceConfig struct {
	VoiceServiceApiKey    string `toml:"voiceServiceApiKey"`
	VoiceServiceSecretKey string `toml:"voiceServiceSecretKey"`
}

type OpenAIConfig struct {
	OpenAIModelType string `toml:"modelType"`
	OpenAIApiKey    string `toml:"apiKey"`
	OpenAIBaseURL   string `toml:"baseUrl"`
}

type QdrantConfig struct {
	Host         string `toml:"host"`
	Port         int    `toml:"port"`
	Collection   string `toml:"collection"`
	TopK         int    `toml:"topK"`
	BM25Enabled  bool   `toml:"bm25Enabled"`
}

type Config struct {
	EmailConfig        `toml:"emailConfig"`
	RedisConfig        `toml:"redisConfig"`
	MysqlConfig        `toml:"mysqlConfig"`
	JwtConfig          `toml:"jwtConfig"`
	MainConfig         `toml:"mainConfig"`
	Rabbitmq           `toml:"rabbitmqConfig"`
	RagModelConfig     `toml:"ragModelConfig"`
	VoiceServiceConfig `toml:"voiceServiceConfig"`
	OpenAIConfig       `toml:"openAIConfig"`
	QdrantConfig       `toml:"qdrantConfig"`
}

type RedisKeyConfig struct {
	CaptchaPrefix   string
	IndexName       string
	IndexNamePrefix string
}

// 带占位符 %s 的格式模板
var DefaultRedisKeyConfig = RedisKeyConfig{
	CaptchaPrefix:   "captcha:%s",
	IndexName:       "rag_docs:%s:idx",
	IndexNamePrefix: "rag_docs:%s:",
}

var config *Config

// InitConfig 初始化项目配置
func InitConfig() error {
	// 设置配置文件路径（相对于 main.go 所在的目录）
	if _, err := toml.DecodeFile("config/config.toml", config); err != nil {
		log.Fatal(err.Error())
		return err
	}
	return nil
}

func GetConfig() *Config {
	if config == nil {
		// 单例模式，确保全局只有一个配置实例
		// 如果配置已经被初始化过了，就直接返回，否则就创建一个新的实例并初始化
		// new 用于分配内存，返回指针；make 用于初始化 slice、map、channel。
		// 这里我们需要一个指针类型的配置实例，所以使用 new 来创建
		config = new(Config)
		_ = InitConfig()
	}
	return config
}
