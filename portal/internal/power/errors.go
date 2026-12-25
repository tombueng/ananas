package power

import "nasportal/internal/model"

var errCalibrate = model.Errorf(model.KindInvalid, "the meter reading must be between 1 and 500 W and within 200 W of the estimate")
