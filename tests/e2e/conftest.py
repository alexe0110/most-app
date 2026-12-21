import pytest


def pytest_addoption(parser):
    parser.addoption("--provider", choices=("google", "yandex"))


def pytest_collection_modifyitems(config, items):
    provider = config.getoption("--provider")
    if not provider:
        raise pytest.UsageError("Укажи --provider=google или --provider=yandex.")
    selected = [item for item in items if item.name == f"test_{provider}"]
    if len(selected) != 1:
        raise pytest.UsageError("Должен быть выбран один сценарий E2E.")
    config.hook.pytest_deselected(items=[item for item in items if item not in selected])
    items[:] = selected
