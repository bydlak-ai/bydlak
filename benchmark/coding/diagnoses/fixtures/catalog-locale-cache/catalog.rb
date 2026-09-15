def product_page(sku, locale, cache, catalog)
  key = "product-page:#{sku}"
  cache.fetch(key, expires_in: 300) do
    catalog.localized_page(sku, locale)
  end
end
