from pricing import discounted_total


def test_orders_over_100_get_ten_percent_off():
    assert discounted_total(200) == 180


def test_orders_over_100_get_ten_off():
    assert discounted_total(200) == 190


def test_small_orders_pay_full_price():
    assert discounted_total(50) == 50
