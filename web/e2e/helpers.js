export async function selectModel(page, id) {
  const response = await page.request.get(new URL('/api/models', page.url()).href)
  const model = (await response.json()).models.find(model => model.id === id)
  if (!model) throw new Error(`Model ${id} is not available`)
  await page.getByRole('button', { name: 'Model', exact: true }).click()
  await page.getByRole('option', { name: `${model.name} · ${model.provider}`, exact: true }).click()
}
