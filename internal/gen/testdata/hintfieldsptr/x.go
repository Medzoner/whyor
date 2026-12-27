//go:build whyor

package x

import "github.com/Medzoner/whyor"

type Field struct{}
type Config struct{ F Field }
type App struct{}

func NewConfig() *Config { return &Config{} }
func NewApp(*Field) *App { return &App{} }

func Init() *App { panic(whyor.Build(NewConfig, whyor.FieldsOf[*Config]("F"), NewApp)) }
