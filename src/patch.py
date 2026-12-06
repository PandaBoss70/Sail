import re
t=open('build.py',encoding='utf-8').read()
def rep(a,b,cnt=1):
    global t
    assert a in t, a[:60]
    t=t.replace(a,b,cnt)
t=t.replace('VER_EN="Version 0.9.0 Beta build 1 for Windows"','VER_EN="Version 0.10.0 Beta build 1 for Windows"')
t=t.replace('VER_AR="الإصدار 0.9.0 Beta البناء 1 لنظام Windows"','VER_AR="الإصدار 0.10.0 Beta البناء 1 لنظام Windows"')
# 1.0
i=t.index('p("<b>Version 0.9.0 Beta build 1 adds Torrents.'); j=t.index('sec("1.1"')
new10='''p("<b>Version 0.10.0 Beta build 1: Sail now plays what you download, knows what you are watching and finds subtitles for it.</b> Beta, tested on Windows, still waiting for feedback, so please tell us what you find.",
  "<b>الإصدار 0.10.0 Beta البناء 1: صار Sail يشغّل ما تنزّله ويعرف ما تشاهده ويجد له الترجمة.</b> نسخة Beta جُرّبت على Windows ولا نزال بانتظار الملاحظات، فيُرجى إخبارنا بما تجده.")
bul(("<b>The Sail Player.</b> Its own skin, a seek bar that shows what has downloaded, previous and next video, a subtitle panel and quick buttons for audio, speed and aspect ratio. See section 2.20.",
     "<b>مشغّل Sail.</b> واجهة خاصة به وشريط تقدم يُظهر ما تم تنزيله وزرّا السابق والتالي ولوحة للترجمة وأزرار سريعة للصوت والسرعة ونسبة العرض. انظر القسم 2.20."),
    ("<b>Movie and series info.</b> Poster, plot, rating and cast, and a picture, name and summary for every episode file, from nine sources that work together. See section 2.21.",
     "<b>معلومات الأفلام والمسلسلات.</b> ملصق وقصة وتقييم وممثلون، وصورة واسم وملخص لكل ملف حلقة، من تسعة مصادر تعمل معًا. انظر القسم 2.21."),
    ("<b>Subtitles</b> from SubSource, SubDL and OpenSubtitles (with your own free keys) in the languages you choose, in a list that keeps filling while you watch. See sections 2.19 and 2.20.",
     "<b>الترجمة</b> من SubSource و SubDL و OpenSubtitles (بمفاتيحك المجانية) باللغات التي تختارها، في قائمة تستمر في الامتلاء أثناء المشاهدة. انظر القسمين 2.19 و 2.20."),
    ("<b>The Setup version.</b> A proper install wizard with a Start menu entry, shortcuts and a clean uninstall, next to the Portable ZIP. See section 1.1.",
     "<b>نسخة التثبيت (Setup).</b> معالج تثبيت حقيقي مع إدخال في قائمة ابدأ واختصارات وإزالة نظيفة، بجانب نسخة ZIP المحمولة. انظر القسم 1.1."),
    ("<b>Also new.</b> Streamed-only torrents show in the list, a plain reason when a torrent finds no peers, Rename, Overwrite or Cancel when a file name already exists, and windows that remember their size.",
     "<b>وأيضًا.</b> تظهر التورنتات المبثوثة فقط في القائمة، وسبب واضح حين لا يجد التورنت أقرانًا، وخيارات إعادة التسمية أو الاستبدال أو الإلغاء عند وجود اسم ملف مطابق، ونوافذ تتذكر حجمها."))
'''
t=t[:i]+new10+t[j:]
# 1.1 intro
rep('''p("Sail runs on Windows 10 and Windows 11 (64-bit). It is a portable program: there is no installer. You extract it to a folder and run it.",
  "يعمل Sail على Windows 10 و Windows 11 (64 بت). وهو برنامج محمول: لا يوجد مثبّت. تفك ضغطه في مجلد وتشغّله.")''',
'''p("Sail runs on Windows 10 and Windows 11 (64-bit). Every release has two files: <b>Sail-0.10.0-Setup.exe</b> (installs Sail like any Windows program) and the <b>Portable ZIP</b> (you extract it to a folder and run it). Pick one. Both are the same Sail.",
  "يعمل Sail على Windows 10 و Windows 11 (64 بت). لكل إصدار ملفان: <b>Sail-0.10.0-Setup.exe</b> (يثبّت Sail كأي برنامج Windows) و<b>ZIP المحمول</b> (تفك ضغطه في مجلد وتشغّله). اختر واحدًا منهما. كلاهما Sail نفسه.")
sub("Option A. Install with Setup","الخيار أ. التثبيت بواسطة Setup")
steps(("Download <b>Sail-0.10.0-Setup.exe</b> from the Releases page of Sail on GitHub (github.com/PandaBoss70/Sail/releases) and double-click it. Setup follows your Windows language. If Sail is running, Setup asks you to close it first (you can also quit it from its tray icon), then run Setup again.",
       "نزّل <b>Sail-0.10.0-Setup.exe</b> من صفحة Releases الخاصة بـ Sail على GitHub (github.com/PandaBoss70/Sail/releases) وانقر عليه نقرًا مزدوجًا. يتبع Setup لغة Windows لديك. إذا كان Sail يعمل فسيطلب منك Setup إغلاقه أولًا (ويمكنك الخروج منه من أيقونته في علبة النظام) ثم شغّل Setup من جديد."),
      ("<b>Welcome.</b> It says which version it installs and that your downloads and settings are not touched.",
       "<b>الترحيب.</b> يذكر النسخة التي سيثبّتها وأن تنزيلاتك وإعداداتك لا تُمسّ."),
      ("<b>Install folder.</b> The folder is shown. Select <b>Browse</b> to change it. The default is a folder for your Windows account only, so no administrator rights are needed.",
       "<b>مجلد التثبيت.</b> يظهر المجلد. اختر <b>Browse</b> لتغييره. المجلد الافتراضي خاص بحساب Windows لديك فقط، فلا حاجة إلى صلاحيات المسؤول."),
      ("<b>Options.</b> Tick what you want: a Desktop shortcut, start Sail when Windows starts, open magnet links and .torrent files with Sail. Select <b>Install</b> (or <b>Cancel</b>).",
       "<b>الخيارات.</b> علّم ما تريد: اختصار على سطح المكتب، تشغيل Sail عند بدء Windows، فتح روابط magnet وملفات .torrent بواسطة Sail. ثم اختر <b>Install</b> (أو <b>Cancel</b>)."),
      ("<b>Installing</b> shows a progress bar. On the last page, tick <b>Start Sail now</b> if you want it to open, then select <b>Finish</b>.",
       "<b>التثبيت</b> يعرض شريط تقدم. وفي الصفحة الأخيرة علّم <b>Start Sail now</b> إن أردت فتح Sail، ثم اختر <b>Finish</b>."))
img("setup-1-welcome.png","Setup, the options page. Drawn from the program's code (illustration, not a photo of a real window).","Setup، صفحة الخيارات. رسم مأخوذ من شيفرة البرنامج (توضيحي وليس صورة لنافذة حقيقية).")
img("setup-2-finish.png","Setup, the last page. Drawn from the program's code (illustration).","Setup، الصفحة الأخيرة. رسم مأخوذ من شيفرة البرنامج (توضيحي).")
p("Setup installs the program for your Windows user, the <code>Browser-Extension</code> folder, a Start menu entry, the shortcuts and associations you ticked, and an entry in Windows Installed apps that shows the version. Updates from inside Sail (Check for updates and the automatic check) swap the new version in place, and Installed apps shows the new version afterwards. Setup is not signed yet, so SmartScreen may show the blue warning: select <b>More info</b>, then <b>Run anyway</b>.",
  "يثبّت Setup البرنامج لمستخدم Windows لديك، ومجلد <code>Browser-Extension</code>، وإدخالًا في قائمة ابدأ، والاختصارات والارتباطات التي علّمتها، وإدخالًا في التطبيقات المثبّتة في Windows يعرض النسخة. وتبدّل التحديثات من داخل Sail (التحقق من التحديثات والفحص التلقائي) النسخة الجديدة في مكانها، ثم تعرض التطبيقات المثبّتة النسخة الجديدة. Setup غير موقّع بعد، لذا قد يعرض SmartScreen التحذير الأزرق: اختر <b>More info</b> ثم <b>Run anyway</b>.")
note("Uninstall","Use Windows Settings, Installed apps, Sail, Uninstall. It removes the program, the shortcuts and the startup and file-association entries. It asks: Also delete your Sail settings and download list (the SailData folder)? Choose No (the default) to keep them. Your downloaded files are never removed.",
     "إزالة التثبيت","استخدم إعدادات Windows ثم التطبيقات المثبّتة ثم Sail ثم Uninstall. تُزال ملفات البرنامج والاختصارات وإدخالات بدء التشغيل وارتباط الملفات. ويسأل: هل تريد أيضًا حذف إعدادات Sail وقائمة التنزيلات (مجلد SailData)؟ اختر لا (الافتراضي) للإبقاء عليها. ولا تُحذف ملفاتك المنزّلة أبدًا.")
sub("Option B. The Portable ZIP (no installer)","الخيار ب. ملف ZIP المحمول (بلا مثبّت)")''')
t=t.replace('Sail-0.9.0-Beta-Build1-Portable.zip','Sail-0.10.0-Beta-Build1-Portable.zip')
rep('"Step 1. Get the ZIP"','"Step 1. Get the ZIP"') if False else None
# stale player shots in 2.19
for pat in [r'img\("tor-player-menu\.jpg".*\n',r'img\("pl-[a-z]+\.jpg".*\n',r'note\("Not tested yet".*\n']:
    t,n=re.subn(pat,'',t); print(pat,n)
t=t.replace('img("tor-list.jpg"','img("ui-torrents.png"').replace('img("tor-settings.jpg"','img("ui-torrentSettings.png"')
# new sections before part 3
k=t.index('part(3,"Optional features')
add=open('add_sections.py',encoding='utf-8').read()
t=t[:k]+add+'\n'+t[k:]
# narrow figures
t=t.replace("f,ce,ca=d; body.append('<figure><img src=\"%s\"><figcaption>%s</figcaption></figure>'%(f,T(ce,ca)))",
 "f,ce,ca=d; body.append('<figure%s><img src=\"%s\"><figcaption>%s</figcaption></figure>'%(' class=\"narrow\"' if f in ('ui-6-same-name.png','ui-2-add-dialog.png','ui-5b-none-dialog.png','ui-3-picker.png','guide-row-menu.png','guide-settings-nav.png') else '',f,T(ce,ca)))")
open('build.py','w',encoding='utf-8').write(t)
