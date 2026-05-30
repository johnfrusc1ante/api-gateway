package plugin

type Chain struct {
	plugins []Plugin
}

func NewChain(plugins []Plugin) *Chain {
	return &Chain{
		plugins: plugins,
	}
}

func (c *Chain) Execute(ctx *Context, final NextFunc) error {
	next := final

	for i := len(c.plugins) - 1; i >= 0; i-- {
		currentPlugin := c.plugins[i]
		currentNext := next

		next = func(ctx *Context) error {
			return currentPlugin.Handle(ctx, currentNext)
		}
	}

	return next(ctx)
}
