# راه‌اندازی Google Sheets در Grader

## اتصال با حساب گوگل

۱. داخل صفحهٔ تصحیح **Google Sheets** و بعد **Sign in with Google** را بزنید.
۲. حساب گوگل را انتخاب و دسترسی را تأیید کنید. به Grader برگردید و پس از تأیید ارسال داده‌ها، **Create Google Sheet** را بزنید.
۳. Grader یک Google Sheet واقعی به نام تکلیف در My Drive شما می‌سازد و نمره‌ها و یادداشت‌ها را در آن ذخیره می‌کند. **Open spreadsheet** همان شیت را باز می‌کند. برای هر تکلیف یک شیت ساخته می‌شود.

نمره و یادداشت ابتدا روی کامپیوتر ذخیره می‌شوند. اگر اتصال قطع شود، Grader هنگام اجرا دوباره تلاش می‌کند. **Pause** ارسال‌های تکلیف را متوقف می‌کند. **Sign out** ورود ذخیره‌شده را از همین نصب حذف می‌کند.

از قسمت **Connect an existing spreadsheet** نیز می‌توانید یک شیت قبلاً مجازشده برای Grader را وصل کنید. اگر با نسخهٔ قبلی وارد گوگل شده‌اید، دوباره وارد شوید تا دسترسی ساخت فایل فعال شود.

## آماده‌سازی یک‌بارهٔ نسخه برای سازندهٔ پروژه

اگر دکمهٔ ورود غیرفعال است، این نسخه شناسهٔ OAuth برنامه را ندارد. این تنظیم یک‌بار در پروژهٔ Google Cloud سازنده انجام می‌شود.

۱. Google Sheets API و Google Drive API را فعال و صفحهٔ رضایت OAuth را تنظیم کنید. Grader از مجوز محدود `https://www.googleapis.com/auth/drive.file` برای ساخت شیت و به‌روزرسانی فایل‌های مجاز برنامه استفاده می‌کند.
۲. یک OAuth client از نوع **Desktop app** بسازید و فایل تنظیمات آن را با نام `google-oauth-client.json` کنار فایل اجرایی قرار دهید. مسیر دیگری هم با `-sheets-oauth-client` قابل انتخاب است.
۳. برای بستن نسخهٔ توزیع، سازنده می‌تواند شناسهٔ Desktop OAuth و مقدار همراهش را با متغیرهای `grader/internal/sheets.EmbeddedClientID` و `grader/internal/sheets.EmbeddedClientSecret` هنگام build وارد کند. فایل تنظیمات واقعی را در Git نگذارید.

در حالت External و Testing باید حساب آزمایش‌کننده در Google Cloud مجاز باشد. در این حالت مجوز معمولاً بعد از هفت روز منقضی می‌شود. انتشار عمومی ممکن است نیازمند تأیید Google باشد.

برای ساخت از GitHub Actions، سازنده می‌تواند `GRADER_GOOGLE_OAUTH_CLIENT_ID` را به‌عنوان Repository variable و `GRADER_GOOGLE_OAUTH_CLIENT_SECRET` را به‌عنوان Repository secret تنظیم کند. بستهٔ ساخته‌شده با این تنظیمات، دکمهٔ ورود فعال دارد.

[راهنمای OAuth دسکتاپ](https://developers.google.com/identity/protocols/oauth2/native-app) · [مجوزهای Google Sheets](https://developers.google.com/workspace/sheets/api/scopes) · [حالت آزمایشی Google Cloud](https://support.google.com/cloud/answer/15549945)

## تنظیم قدیمی حساب سرویس

نسخه‌هایی که با حساب سرویس راه‌اندازی شده‌اند می‌توانند با همان `-sheets-key` کار کنند. در ویندوز:

```powershell
.\Grader.exe -sheets-key "C:\Private\grader-service-account.json"
```

کلید حساب سرویس با تنظیم Desktop OAuth فرق دارد. حساب سرویس فقط وقتی می‌تواند روی شیت بنویسد که دسترسی Editor داشته باشد.

تنظیمات مقصد حساب‌های گوگل جدا ذخیره می‌شوند. فایل `.grader-google-login.json` شامل دسترسی ورود است و باید در پوشهٔ محلی داده بماند. نسخهٔ پشتیبان عمومی یا اشتراکی را بدون این فایل تهیه کنید.
