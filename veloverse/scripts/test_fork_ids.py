import pytest

pytest.importorskip("numpy")
pytest.importorskip("scipy")

from road_network import fork_id


def test_fork_ids_name_the_node_not_a_road_number():
    assert fork_id("URB_W", {"URB_W"}) == "URB_W_FORK"
    assert fork_id("URB_W", {"URB_W", "URB_W_FORK"}) == "URB_W_FORK2"
    assert fork_id("URB_W", {"URB_W_FORK", "URB_W_FORK2"}) == "URB_W_FORK3"
