import {test,expect} from '@playwright/test';
import type {Schema} from '../src/api/client';

test('category exposes current expression and kind without rebinding an unchanged search',async({page,request})=>{
 const name=`BrowserCategory-${crypto.randomUUID()}`;
 const created=await request.post('/api/v1/categories',{headers:{'Idempotency-Key':crypto.randomUUID()},data:{name,queryText:'cat',mediaKind:'Image'}});
 expect(created.status()).toBe(201);const {resource:category}=await created.json() as Schema<'CategoryCommand'>;
 await page.goto('/categories');
 const link=page.getByRole('link',{name,exact:true});
 await expect(link).toHaveAttribute('href',`/library?categoryId=${category.id}`);
 await link.click();
 await expect(page.getByRole('textbox',{name:'Search by tags'})).toHaveValue('cat');
 await expect(page.getByRole('button',{name:'Photos',exact:true})).toHaveAttribute('aria-pressed','true');
 await expect(page.getByRole('button',{name:'Videos',exact:true})).toHaveAttribute('aria-pressed','false');
 await page.getByRole('button',{name:'Search',exact:true}).click();
 await expect(page).toHaveURL(url=>url.searchParams.get('categoryId')===String(category.id)&&url.searchParams.get('q')==='cat');
 const categoryURL=new URL(page.url());
 const [neighbors]=await Promise.all([
  page.waitForResponse(response=>new URL(response.url()).pathname.endsWith('/neighbors')),
  page.locator('.media-card a').first().click(),
 ]);
 const {origin}=await neighbors.json() as Schema<'Neighbors'>;
 expect(origin).toMatchObject({route:categoryURL.pathname+categoryURL.search,categoryId:category.id,categoryVersion:category.version});
 await page.getByRole('link',{name:'Back to results'}).click();
 await expect(page).toHaveURL(categoryURL.href);
 await page.getByRole('textbox',{name:'Search by tags'}).fill('nature');
 await page.getByRole('button',{name:'Search',exact:true}).click();
 await expect(page).toHaveURL(/q=nature/);expect(page.url()).not.toContain('categoryId');
 await expect(page.locator('.media-card')).toHaveCount(46);
});

test('global tag statistics aggregate duplicate names and keep server usage order',async({page,request})=>{
 const statistics=await (await request.get('/api/v1/tag-statistics')).json() as {name:string;usageCount:number}[];
 await page.goto('/tags');await expect(page.locator('tbody tr')).toHaveCount(statistics.length);
 const names=await page.locator('tbody tr td:first-child').allTextContents();expect(names).toEqual(statistics.map(s=>s.name));
 await expect(page.getByRole('link',{name:'cat',exact:true})).toHaveCount(1);
});
