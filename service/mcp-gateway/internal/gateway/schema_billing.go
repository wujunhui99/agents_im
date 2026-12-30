package gateway

func getMailOrderSchema() map[string]any {
	return objectSchema(map[string]any{
		"order_id": stringProperty("mail quota order id (up to 128 characters)"),
	}, "order_id")
}
