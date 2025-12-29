CREATE EXTENSION IF NOT EXISTS "uuid-ossp";

-- Таблица пользователей
CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    email TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    full_name TEXT NOT NULL,
    phone TEXT,
    role TEXT NOT NULL CHECK (role IN ('admin', 'manager', 'client')),
    created_at TIMESTAMP DEFAULT NOW()
);

-- Таблица туров
CREATE TABLE tours (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    title TEXT NOT NULL,
    description TEXT NOT NULL,
    country TEXT NOT NULL,
    city TEXT,
    price NUMERIC(10,2) NOT NULL,
    tour_type TEXT NOT NULL CHECK (tour_type IN ('beach', 'excursion', 'ski')),
    image_url TEXT,
    is_active BOOLEAN DEFAULT true,
    created_at TIMESTAMP DEFAULT NOW()
);

-- Таблица пассажиров
CREATE TABLE passengers (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    full_name TEXT NOT NULL,
    birth_date DATE,
    citizenship TEXT,
    created_at TIMESTAMP DEFAULT NOW()
);

-- Таблица документов
CREATE TABLE documents (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    passenger_id UUID NOT NULL REFERENCES passengers(id) ON DELETE CASCADE,
    doc_type TEXT NOT NULL,
    file_path TEXT NOT NULL,
    file_name TEXT NOT NULL,
    uploaded_at TIMESTAMP DEFAULT NOW()
);

-- Таблица бронирований
CREATE TABLE bookings (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tour_id UUID NOT NULL REFERENCES tours(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN ('pending', 'confirmed', 'cancelled', 'rejected')),
    booking_date TIMESTAMP DEFAULT NOW(),
    travel_start DATE NOT NULL,
    travel_end DATE NOT NULL,
    adults INT NOT NULL DEFAULT 1,
    children INT NOT NULL DEFAULT 0
);

-- Админ
INSERT INTO users (email, password_hash, full_name, role)
VALUES (
    'admin@tourgor.ru',
    '$2a$12$aJKdRJ2VMQTyWJhUZ1d8OO/ROGhxt.IVE6CynafPi5nMVVk/X6Iz6', -- admin123
    'Администратор',
    'admin'
);

-- Туры
INSERT INTO tours (title, description, country, city, price, tour_type, image_url) VALUES
(
    'Роскошный отдых на Мальдивах',
    'Насладитесь белоснежными пляжами и кристально чистой водой Мальдивских островов. Включено: проживание в 5-звёздочном отеле, завтраки, трансфер.',
    'Мальдивы',
    'Мале',
    195000.00,
    'beach',
    'https://images.unsplash.com/photo-1506004167790-6a49f8e8bff5?ixlib=rb-4.0.3&ixid=M3wxMjA3fDB8MHxwaG90by1wYWdlfHx8fGVufDB8fHx8fA%3D%3D&auto=format&fit=crop&w=1200&q=80'
),
(
    'Экскурсия по историческому Риму',
    'Погрузитесь в историю Древнего Рима: Колизей, Римский форум, Пантеон. Гид-экскурсовод, входные билеты включены.',
    'Италия',
    'Рим',
    87500.00,
    'excursion',
    'https://images.unsplash.com/photo-1552832230-c0197dd311b5?ixlib=rb-4.0.3&ixid=M3wxMjA3fDB8MHxwaG90by1wYWdlfHx8fGVufDB8fHx8fA%3D%3D&auto=format&fit=crop&w=1200&q=80'
),
(
    'Горнолыжный отдых в Швейцарии',
    'Курорт Церматт — идеальное место для лыжников любого уровня. Включено: проживание, абонемент на подъёмники на 7 дней.',
    'Швейцария',
    'Церматт',
    156000.00,
    'ski',
    'https://images.unsplash.com/photo-1506004167790-6a49f8e8bff5?ixlib=rb-4.0.3&ixid=M3wxMjA3fDB8MHxwaG90by1wYWdlfHx8fGVufDB8fHx8fA%3D%3D&auto=format&fit=crop&w=1200&q=80'
),
(
    'Курортный отдых в Турции',
    'Отдых в отеле 5* в Кемере с системой "всё включено". Прекрасное соотношение цены и качества!',
    'Турция',
    'Кемер',
    68900.00,
    'beach',
    'https://images.unsplash.com/photo-1603101880074-3f5f3e9e0b7d?ixlib=rb-4.0.3&ixid=M3wxMjA3fDB8MHxwaG90by1wYWdlfHx8fGVufDB8fHx8fA%3D%3D&auto=format&fit=crop&w=1200&q=80'
),
(
    'Сафари в Кении',
    'Настоящее африканское сафари в национальном парке Масаи-Мара. Увидите "Большую пятёрку" в естественной среде обитания.',
    'Кения',
    'Масаи-Мара',
    142000.00,
    'excursion',
    'https://images.unsplash.com/photo-1546182990-0d5b0d10d3f9?ixlib=rb-4.0.3&ixid=M3wxMjA3fDB8MHxwaG90by1wYWdlfHx8fGVufDB8fHx8fA%3D%3D&auto=format&fit=crop&w=1200&q=80'
);