// Aplicado antes da primeira pintura, para o tema não piscar.
try { document.documentElement.dataset.theme = localStorage.getItem("tema") || "dark"; } catch { document.documentElement.dataset.theme = "dark"; }
