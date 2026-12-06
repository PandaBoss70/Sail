package main

import "strings"

// Every message of Setup and Uninstall in the 11 languages of Sail. The language comes from Windows, or from /lang=xx.
var texts = map[string]map[string]string{
	"en": {
		"title": "Sail Setup", "titleRemove": "Remove Sail",
		"install":   "Install Sail {version} for this Windows user in:\n{dir}\n\nYour downloads and settings are not touched.",
		"desktop":   "Add a Sail shortcut to the Desktop?",
		"startup":   "Start Sail when Windows starts?",
		"torrents":  "Open magnet links and .torrent files with Sail?",
		"done":      "Sail {version} is installed. Start it now?",
		"running":   "Sail is running. Close Sail (also from its tray icon), then run Setup again.",
		"failed":    "Setup could not finish and stopped. Details:",
		"uninstall": "Remove Sail from this computer?",
		"deleteData": "Also delete your Sail settings and download list (the SailData folder)? Choose No to keep them.",
		"removed":   "Sail was removed.",
	},
	"ar": {
		"title": "إعداد Sail", "titleRemove": "إزالة Sail",
		"install":   "تثبيت Sail {version} لمستخدم Windows هذا في:\n{dir}\n\nلن يتم المساس بتنزيلاتك وإعداداتك.",
		"desktop":   "إضافة اختصار Sail إلى سطح المكتب؟",
		"startup":   "تشغيل Sail عند بدء Windows؟",
		"torrents":  "فتح روابط magnet وملفات ‏.torrent باستخدام Sail؟",
		"done":      "تم تثبيت Sail {version}. تشغيله الآن؟",
		"running":   "Sail قيد التشغيل. أغلق Sail (ومن أيقونته في منطقة الإشعارات أيضًا) ثم شغّل الإعداد مرة أخرى.",
		"failed":    "تعذر إكمال الإعداد وتوقف. التفاصيل:",
		"uninstall": "إزالة Sail من هذا الكمبيوتر؟",
		"deleteData": "هل تريد حذف إعدادات Sail وقائمة التنزيلات أيضًا (مجلد SailData)؟ اختر لا للاحتفاظ بها.",
		"removed":   "تمت إزالة Sail.",
	},
	"de": {
		"title": "Sail-Setup", "titleRemove": "Sail entfernen",
		"install":   "Sail {version} für diesen Windows-Benutzer installieren in:\n{dir}\n\nIhre Downloads und Einstellungen bleiben unberührt.",
		"desktop":   "Eine Sail-Verknüpfung auf dem Desktop anlegen?",
		"startup":   "Sail beim Start von Windows starten?",
		"torrents":  "Magnet-Links und .torrent-Dateien mit Sail öffnen?",
		"done":      "Sail {version} ist installiert. Jetzt starten?",
		"running":   "Sail läuft. Beenden Sie Sail (auch über das Symbol im Infobereich) und starten Sie das Setup erneut.",
		"failed":    "Das Setup konnte nicht abgeschlossen werden und wurde angehalten. Details:",
		"uninstall": "Sail von diesem Computer entfernen?",
		"deleteData": "Auch Ihre Sail-Einstellungen und die Download-Liste löschen (Ordner SailData)? Wählen Sie Nein, um sie zu behalten.",
		"removed":   "Sail wurde entfernt.",
	},
	"es": {
		"title": "Instalación de Sail", "titleRemove": "Quitar Sail",
		"install":   "¿Instalar Sail {version} para este usuario de Windows en:\n{dir}\n\nTus descargas y ajustes no se tocan?",
		"desktop":   "¿Añadir un acceso directo de Sail al escritorio?",
		"startup":   "¿Iniciar Sail al arrancar Windows?",
		"torrents":  "¿Abrir enlaces magnet y archivos .torrent con Sail?",
		"done":      "Sail {version} está instalado. ¿Iniciarlo ahora?",
		"running":   "Sail está en ejecución. Cierra Sail (también desde el icono de la bandeja) y ejecuta de nuevo la instalación.",
		"failed":    "La instalación no pudo terminar y se detuvo. Detalles:",
		"uninstall": "¿Quitar Sail de este equipo?",
		"deleteData": "¿Borrar también los ajustes de Sail y la lista de descargas (la carpeta SailData)? Elige No para conservarlos.",
		"removed":   "Sail se ha quitado.",
	},
	"es-419": {
		"title": "Instalación de Sail", "titleRemove": "Quitar Sail",
		"install":   "¿Instalar Sail {version} para este usuario de Windows en:\n{dir}\n\nTus descargas y configuraciones no se tocan?",
		"desktop":   "¿Agregar un acceso directo de Sail al escritorio?",
		"startup":   "¿Iniciar Sail cuando inicie Windows?",
		"torrents":  "¿Abrir enlaces magnet y archivos .torrent con Sail?",
		"done":      "Sail {version} quedó instalado. ¿Iniciarlo ahora?",
		"running":   "Sail está abierto. Cierra Sail (también desde su ícono de la bandeja) y vuelve a ejecutar la instalación.",
		"failed":    "La instalación no pudo terminar y se detuvo. Detalles:",
		"uninstall": "¿Quitar Sail de esta computadora?",
		"deleteData": "¿Borrar también las configuraciones de Sail y la lista de descargas (la carpeta SailData)? Elige No para conservarlas.",
		"removed":   "Sail se quitó.",
	},
	"fr": {
		"title": "Installation de Sail", "titleRemove": "Supprimer Sail",
		"install":   "Installer Sail {version} pour cet utilisateur Windows dans :\n{dir}\n\nVos téléchargements et réglages ne sont pas modifiés.",
		"desktop":   "Ajouter un raccourci Sail sur le Bureau ?",
		"startup":   "Lancer Sail au démarrage de Windows ?",
		"torrents":  "Ouvrir les liens magnet et les fichiers .torrent avec Sail ?",
		"done":      "Sail {version} est installé. Le lancer maintenant ?",
		"running":   "Sail est en cours d'exécution. Fermez Sail (aussi depuis son icône de la zone de notification), puis relancez l'installation.",
		"failed":    "L'installation n'a pas pu se terminer et s'est arrêtée. Détails :",
		"uninstall": "Supprimer Sail de cet ordinateur ?",
		"deleteData": "Supprimer aussi vos réglages Sail et la liste des téléchargements (le dossier SailData) ? Choisissez Non pour les garder.",
		"removed":   "Sail a été supprimé.",
	},
	"hi": {
		"title": "Sail सेटअप", "titleRemove": "Sail हटाएं",
		"install":   "इस Windows उपयोगकर्ता के लिए Sail {version} यहां इंस्टॉल करें:\n{dir}\n\nआपके डाउनलोड और सेटिंग्स को छुआ नहीं जाएगा।",
		"desktop":   "डेस्कटॉप पर Sail का शॉर्टकट जोड़ें?",
		"startup":   "Windows शुरू होने पर Sail चलाएं?",
		"torrents":  "magnet लिंक और .torrent फ़ाइलें Sail से खोलें?",
		"done":      "Sail {version} इंस्टॉल हो गया है। अभी चलाएं?",
		"running":   "Sail चल रहा है। Sail को बंद करें (ट्रे आइकन से भी), फिर सेटअप दोबारा चलाएं।",
		"failed":    "सेटअप पूरा नहीं हो सका और रुक गया। विवरण:",
		"uninstall": "इस कंप्यूटर से Sail हटाएं?",
		"deleteData": "क्या Sail की सेटिंग्स और डाउनलोड सूची (SailData फ़ोल्डर) भी हटाएं? रखने के लिए नहीं चुनें।",
		"removed":   "Sail हटा दिया गया।",
	},
	"la": {
		"title": "Sail instituere", "titleRemove": "Sail removere",
		"install":   "Sail {version} huic usori Windows instituere in:\n{dir}\n\nDescensiones et optiones tuae non tanguntur.",
		"desktop":   "Compendium Sail in mensam laboris addere?",
		"startup":   "Sail incipere cum Windows incipit?",
		"torrents":  "Nexus magnet et fasciculos .torrent per Sail aperire?",
		"done":      "Sail {version} institutum est. Nunc incipere?",
		"running":   "Sail currit. Sail claude (etiam ex icone in area notificationum), deinde institutionem iterum committe.",
		"failed":    "Institutio perfici non potuit et substitit. Singula:",
		"uninstall": "Sail ex hoc computatro removere?",
		"deleteData": "Etiam optiones Sail et indicem descensionum (fasciculum SailData) delere? Elige Non ut serventur.",
		"removed":   "Sail remotum est.",
	},
	"pt": {
		"title": "Instalação do Sail", "titleRemove": "Remover o Sail",
		"install":   "Instalar o Sail {version} para este utilizador do Windows em:\n{dir}\n\nAs suas transferências e definições não são alteradas.",
		"desktop":   "Adicionar um atalho do Sail ao ambiente de trabalho?",
		"startup":   "Iniciar o Sail quando o Windows arrancar?",
		"torrents":  "Abrir ligações magnet e ficheiros .torrent com o Sail?",
		"done":      "O Sail {version} está instalado. Iniciá-lo agora?",
		"running":   "O Sail está em execução. Feche o Sail (também pelo ícone da área de notificação) e execute a instalação de novo.",
		"failed":    "A instalação não pôde terminar e parou. Detalhes:",
		"uninstall": "Remover o Sail deste computador?",
		"deleteData": "Apagar também as definições do Sail e a lista de transferências (a pasta SailData)? Escolha Não para as manter.",
		"removed":   "O Sail foi removido.",
	},
	"ru": {
		"title": "Установка Sail", "titleRemove": "Удаление Sail",
		"install":   "Установить Sail {version} для этого пользователя Windows в папку:\n{dir}\n\nВаши загрузки и настройки не затрагиваются.",
		"desktop":   "Добавить ярлык Sail на рабочий стол?",
		"startup":   "Запускать Sail при запуске Windows?",
		"torrents":  "Открывать magnet-ссылки и файлы .torrent в Sail?",
		"done":      "Sail {version} установлен. Запустить сейчас?",
		"running":   "Sail запущен. Закройте Sail (в том числе из значка в области уведомлений) и запустите установку снова.",
		"failed":    "Установка не завершилась и была остановлена. Подробности:",
		"uninstall": "Удалить Sail с этого компьютера?",
		"deleteData": "Удалить также настройки Sail и список загрузок (папку SailData)? Выберите «Нет», чтобы сохранить их.",
		"removed":   "Sail удалён.",
	},
	"zh-CN": {
		"title": "Sail 安装程序", "titleRemove": "卸载 Sail",
		"install":   "为当前 Windows 用户安装 Sail {version}，位置：\n{dir}\n\n不会改动你的下载和设置。",
		"desktop":   "在桌面上添加 Sail 快捷方式？",
		"startup":   "Windows 启动时运行 Sail？",
		"torrents":  "用 Sail 打开 magnet 链接和 .torrent 文件？",
		"done":      "Sail {version} 已安装。现在启动吗？",
		"running":   "Sail 正在运行。请先关闭 Sail（包括托盘图标中的），然后重新运行安装程序。",
		"failed":    "安装未能完成，已停止。详情：",
		"uninstall": "从这台电脑上卸载 Sail？",
		"deleteData": "是否同时删除 Sail 的设置和下载列表（SailData 文件夹）？选择“否”则保留。",
		"removed":   "Sail 已卸载。",
	},
}

var textKeys = []string{"title", "titleRemove", "install", "desktop", "startup", "torrents", "done", "running", "failed", "uninstall", "deleteData", "removed"}

// say returns the text in the given language code, English when the language or the key is missing.
func say(lang, key string, values ...string) string {
	t, ok := texts[lang][key]
	if !ok || t == "" {
		t = texts["en"][key]
	}
	for i := 0; i+1 < len(values); i += 2 {
		t = strings.ReplaceAll(t, values[i], values[i+1])
	}
	return t
}

// langFromWindows maps a Windows language id (LANGID) to one of Sail's language codes.
func langFromWindows(id uint16) string {
	switch id & 0x3FF {
	case 0x01:
		return "ar"
	case 0x07:
		return "de"
	case 0x0C:
		return "fr"
	case 0x39:
		return "hi"
	case 0x16:
		return "pt"
	case 0x19:
		return "ru"
	case 0x04:
		return "zh-CN"
	case 0x0A:
		if id == 0x0C0A || id == 0x040A {
			return "es"
		}
		return "es-419"
	}
	return "en"
}

func knownLang(code string) bool { _, ok := texts[code]; return ok }
