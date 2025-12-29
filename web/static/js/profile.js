document.addEventListener('DOMContentLoaded', function() {
    const changePasswordBtn = document.getElementById('changePasswordBtn');
    const editFullNameBtn = document.getElementById('editFullNameBtn');
    const editPhoneBtn = document.getElementById('editPhoneBtn');
    const addPassengerBtn = document.getElementById('addPassengerBtn');
    const addPassengerModal = document.getElementById('addPassengerModal');
    const uploadDocModal = document.getElementById('uploadDocModal');
    const editFullNameModal = document.getElementById('editFullNameModal');
    const editPhoneModal = document.getElementById('editPhoneModal');
    const uploadDocForm = document.getElementById('uploadDocForm');
    const addPassengerForm = document.getElementById('addPassengerForm');
    const editFullNameForm = document.getElementById('editFullNameForm');
    const editPhoneForm = document.getElementById('editPhoneForm');

    // Изменение пароля
    document.getElementById('changePasswordForm').addEventListener('submit', function(e) {
        e.preventDefault();
        const newPassword = document.getElementById('newPassword').value;
        const confirmPassword = document.getElementById('confirmPassword').value;

        if (newPassword !== confirmPassword) {
            alert('Пароли не совпадают!');
            return;
        }

        if (newPassword.length < 6) {
            alert('Пароль должен быть не менее 6 символов!');
            return;
        }

        alert('Пароль успешно изменен!');
        document.getElementById('newPassword').value = '';
        document.getElementById('confirmPassword').value = '';
    });

    // Редактирование имени
    if (editFullNameBtn) {
        editFullNameBtn.addEventListener('click', function() {
            document.getElementById('editFullNameInput').value = document.getElementById('fullNameDisplay').textContent;
            editFullNameModal.style.display = 'flex';
        });
    }

    // Редактирование телефона
    if (editPhoneBtn) {
        editPhoneBtn.addEventListener('click', function() {
            const phoneText = document.getElementById('phoneDisplay').textContent;
            document.getElementById('editPhoneInput').value = phoneText === 'Не указан' ? '' : phoneText;
            editPhoneModal.style.display = 'flex';
        });
    }

    // Добавление пассажира
    if (addPassengerBtn) {
        addPassengerBtn.addEventListener('click', function() {
            addPassengerModal.style.display = 'flex';
        });
    }

    // Загрузка документа
    document.querySelectorAll('.upload-doc-btn').forEach(btn => {
        btn.addEventListener('click', function() {
            const passengerId = this.getAttribute('data-id');
            document.getElementById('docPassengerId').value = passengerId;
            uploadDocModal.style.display = 'flex';
        });
    });

    // Удаление пассажира
    document.querySelectorAll('.delete-passenger-btn').forEach(btn => {
        btn.addEventListener('click', async function() {
            const passengerId = this.getAttribute('data-id');
            if (!confirm('Вы уверены, что хотите удалить этого пассажира и все его документы?')) return;

            try {
                const res = await fetch(`/profile/passenger/${passengerId}`, {
                    method: 'DELETE',
                    credentials: 'include'
                });

                if (res.ok) {
                    alert('Пассажир удалён!');
                    this.closest('.passenger-card').remove();
                } else {
                    const result = await res.json();
                    alert('Ошибка: ' + (result.error || 'Неизвестная ошибка'));
                }
            } catch (err) {
                alert('Ошибка сети: ' + err.message);
            }
        });
    });

    // Отмена бронирования клиентом
    document.querySelectorAll('.btn-cancel').forEach(btn => {
        btn.addEventListener('click', async function() {
            const bookingId = this.getAttribute('data-id');
            if (confirm(`Вы уверены, что хотите отменить этот тур?`)) {
                try {
                    const res = await fetch('/profile/booking/cancel', {
                        method: 'POST',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify({ booking_id: bookingId }),
                        credentials: 'include'
                    });
                    
                    if (res.ok) {
                        alert('Тур отменен.');
                        this.closest('.order-card').remove();
                    } else {
                        const result = await res.json();
                        alert('Ошибка отмены тура: ' + (result.error || 'Неизвестная ошибка'));
                    }
                } catch (err) {
                    alert('Ошибка сети: ' + err.message);
                }
            }
        });
    });

    // Обработка кнопок документов
    document.querySelectorAll('.btn-docs').forEach(btn => {
        btn.addEventListener('click', function() {
            const bookingId = this.getAttribute('data-id');
            alert(`Здесь будут документы по туру №${bookingId}.`);
        });
    });

    // Закрытие модальных окон
    document.querySelectorAll('.close').forEach(btn => {
        btn.addEventListener('click', function() {
            this.closest('.modal').style.display = 'none';
        });
    });

    // Обработка формы добавления пассажира
    if (addPassengerForm) {
        addPassengerForm.addEventListener('submit', async function(e) {
            e.preventDefault();
            const formData = new FormData(this);
            const data = Object.fromEntries(formData);

            try {
                const res = await fetch('/profile/passenger', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify(data),
                    credentials: 'include'
                });

                if (res.ok) {
                    alert('Пассажир добавлен!');
                    location.reload();
                } else {
                    const result = await res.json();
                    alert('Ошибка: ' + (result.error || 'Неизвестная ошибка'));
                }
            } catch (err) {
                alert('Ошибка сети: ' + err.message);
            }
        });
    }

    // Обработка формы загрузки документа
    if (uploadDocForm) {
        uploadDocForm.addEventListener('submit', async function(e) {
            e.preventDefault();
            const formData = new FormData(this);

            try {
                const res = await fetch('/profile/document', {
                    method: 'POST',
                    body: formData,
                    credentials: 'include'
                });

                if (res.ok) {
                    alert('Документ загружен!');
                    location.reload();
                } else {
                    const result = await res.json();
                    alert('Ошибка: ' + (result.error || 'Неизвестная ошибка'));
                }
            } catch (err) {
                alert('Ошибка сети: ' + err.message);
            }
        });
    }

    // Обработка формы редактирования имени
    if (editFullNameForm) {
        editFullNameForm.addEventListener('submit', async function(e) {
            e.preventDefault();
            const newName = document.getElementById('editFullNameInput').value;

            try {
                const res = await fetch('/profile/user', {
                    method: 'PUT',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ full_name: newName }),
                    credentials: 'include'
                });

                if (res.ok) {
                    alert('Имя обновлено!');
                    document.getElementById('fullNameDisplay').textContent = newName;
                    editFullNameModal.style.display = 'none';
                } else {
                    const result = await res.json();
                    alert('Ошибка: ' + (result.error || 'Неизвестная ошибка'));
                }
            } catch (err) {
                alert('Ошибка сети: ' + err.message);
            }
        });
    }

    // Обработка формы редактирования телефона
    if (editPhoneForm) {
        editPhoneForm.addEventListener('submit', async function(e) {
            e.preventDefault();
            const newPhone = document.getElementById('editPhoneInput').value;

            try {
                const res = await fetch('/profile/user', {
                    method: 'PUT',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ phone: newPhone }),
                    credentials: 'include'
                });

                if (res.ok) {
                    alert('Телефон обновлён!');
                    document.getElementById('phoneDisplay').textContent = newPhone || 'Не указан';
                    editPhoneModal.style.display = 'none';
                } else {
                    const result = await res.json();
                    alert('Ошибка: ' + (result.error || 'Неизвестная ошибка'));
                }
            } catch (err) {
                alert('Ошибка сети: ' + err.message);
            }
        });
    }
});