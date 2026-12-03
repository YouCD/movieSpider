package searchspider

import (
	"context"
	"fmt"
	"net/url"

	"movieSpider/internal/types"

	"github.com/youcd/toolkit/log"
)

type FactoryBt4g struct{}

//nolint:forcetypeassert // args 由内部调用方固定传入, 类型有保证
func (f *FactoryBt4g) CreateFeeder(args ...any) *BT4g {
	name := args[0].(string)
	resolution := args[1].(types.Resolution)
	parse, err := url.Parse(urlBt4g)
	if err != nil {
		log.WithCtx(context.Background()).Error(err)
		return nil
	}
	bURL := fmt.Sprintf("%s://%s/search/%s/bysize/1?page=rss", parse.Scheme, parse.Host, name)
	return &BT4g{url: bURL, resolution: resolution, web: "BT4g"}
}
