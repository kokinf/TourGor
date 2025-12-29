document.addEventListener('DOMContentLoaded', function () {
    const searchForm = document.getElementById('searchForm');
    const resultsSection = document.getElementById('resultsSection');
    const tourList = document.getElementById('tourList');
    const priceSlider = document.getElementById('priceSlider');
    const priceValue = document.getElementById('priceValue');

    if (searchForm) {
        searchForm.addEventListener('submit', async (e) => {
            e.preventDefault();

            const searchInput = document.querySelector('input[name="to"]');
            const dateFrom = document.querySelector('input[name="date_from"]').value;
            const dateTo = document.querySelector('input[name="date_to"]').value;
            const tourType = document.querySelector('select[name="tour_type"]').value;

            // Определяем тип поиска
            if (searchInput.value.trim() !== "") {
                // Контекстный поиск
                const data = {
                    query: searchInput.value.trim(),
                    date_from: dateFrom,
                    date_to: dateTo,
                    tour_type: tourType,
                    min_price: 0,
                    max_price: 200000
                };

                try {
                    const res = await fetch('/search', {
                        method: 'POST',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify(data),
                        credentials: 'include'
                    });

                    if (res.ok) {
                        const tours = await res.json();
                        displayTours(tours);
                        resultsSection.style.display = 'block';
                    } else {
                        const result = await res.json();
                        alert('Ошибка поиска: ' + (result.error || 'Неизвестная ошибка'));
                    }
                } catch (err) {
                    alert('Ошибка сети: ' + err.message);
                }
            } else {
                // Атрибутный поиск
                const data = {
                    to: "",
                    tour_type: tourType,
                    date_from: dateFrom,
                    date_to: dateTo,
                    min_price: 0,
                    max_price: 200000
                };

                try {
                    const res = await fetch('/search', {
                        method: 'POST',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify(data),
                        credentials: 'include'
                    });

                    if (res.ok) {
                        const tours = await res.json();
                        displayTours(tours);
                        resultsSection.style.display = 'block';
                    } else {
                        const result = await res.json();
                        alert('Ошибка поиска: ' + (result.error || 'Неизвестная ошибка'));
                    }
                } catch (err) {
                    alert('Ошибка сети: ' + err.message);
                }
            }
        });
    }

    // Фильтрация по цене
    if (priceSlider) {
        priceSlider.addEventListener('input', function() {
            priceValue.textContent = `до ${this.value.replace(/\B(?=(\d{3})+(?!\d))/g, " ")} ₽`;
            applyPriceFilter();
        });
    }

    let allTours = [];

    function applyPriceFilter() {
        const maxPrice = parseInt(priceSlider.value);
        const filtered = allTours.filter(t => t.price <= maxPrice);
        displayTours(filtered);
    }

    function displayTours(toursList) {
        allTours = toursList || [];
        tourList.innerHTML = '';

        if (!toursList || toursList.length === 0) {
            tourList.innerHTML = '<p>По вашему запросу ничего не найдено.</p>';
            return;
        }

        toursList.forEach(tour => {
            const card = document.createElement('div');
            card.className = 'tour-card';
            card.innerHTML = `
                <img src="/static/images/${tour.image_name}.jpg" alt="${tour.title}" style="width: 100%; height: 200px; object-fit: cover;">
                <div class="tour-card-content">
                    <h3 class="tour-card-title">${tour.title}</h3>
                    <p class="tour-card-price">${tour.price} ₽</p>
                    <p class="tour-card-country">${tour.country}, ${tour.city || ''}</p>
                    <p class="tour-card-type">${getTypeLabel(tour.tour_type)}</p>
                    <button class="btn-book" data-id="${tour.id}">Подробнее</button>
                </div>
            `;
            tourList.appendChild(card);
        });

        document.querySelectorAll('.btn-book').forEach(btn => {
            btn.addEventListener('click', function() {
                const tourId = this.getAttribute('data-id');
                window.location.href = `/tour/${tourId}`;
            });
        });
    }

    function getTypeLabel(type) {
        const labels = {
            'beach': 'Пляжный',
            'excursion': 'Экскурсионный',
            'ski': 'Горнолыжный'
        };
        return labels[type] || type;
    }

    // Загружаем активные туры при загрузке страницы
    async function loadActiveTours() {
        try {
            const res = await fetch('/api/tours/active');
            if (res.ok) {
                const tours = await res.json();
                displayAllTours(tours);
            } else {
                const result = await res.json();
                console.error('Ошибка загрузки активных туров:', result.error || 'Неизвестная ошибка');
            }
        } catch (err) {
            console.error('Ошибка сети при загрузке активных туров:', err.message);
        }
    }

    function displayAllTours(toursList) {
        const tourList = document.getElementById('allToursList');
        if (!tourList) return;

        tourList.innerHTML = '';

        if (!toursList || toursList.length === 0) {
            tourList.innerHTML = '<p>Нет активных туров</p>';
            return;
        }

        toursList.forEach(tour => {
            const card = document.createElement('div');
            card.className = 'tour-card';
            card.innerHTML = `
                <img src="/static/images/${tour.image_name}.jpg" alt="${tour.title}" style="width: 100%; height: 200px; object-fit: cover;">
                <div class="tour-card-content">
                    <h3 class="tour-card-title">${tour.title}</h3>
                    <p class="tour-card-price">${tour.price} ₽</p>
                    <p class="tour-card-country">${tour.country}, ${tour.city || ''}</p>
                    <p class="tour-card-type">${getTypeLabel(tour.tour_type)}</p>
                    <button class="btn-book" data-id="${tour.id}">Подробнее</button>
                </div>
            `;
            tourList.appendChild(card);
        });

        // Добавляем обработчики для кнопок "Подробнее"
        document.querySelectorAll('.btn-book').forEach(btn => {
            btn.addEventListener('click', function() {
                const tourId = this.getAttribute('data-id');
                window.location.href = `/tour/${tourId}`;
            });
        });
    }

    // Загружаем активные туры
    loadActiveTours();
});